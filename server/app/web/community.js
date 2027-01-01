'use strict';

const communitySettings = (() => {
  const thresholdFields = [
    ['unfiltered', 'Sans filtre'], ['operator', 'Opérateur'], ['period', 'Période'],
    ['operatorPeriod', 'Opérateur et période'],
  ];

  function create({api, onSettings, onInvalidate, onUnauthorized, onTabChange}) {
    const element = id => document.getElementById(id);
    const button = element('community-membership');
    const withdrawSuspended = element('community-withdraw-suspended');
    const dialog = element('community-consent');
    const confirmation = element('community-consent-confirm');
    const acknowledgement = element('community-consent-ack');
    const stopDialog = element('community-stop');
    const stopStatus = element('community-stop-status');
    const stopCancel = element('community-stop-cancel');
    const suspend = element('community-confirm-suspend');
    const withdraw = element('community-confirm-withdraw');
    const consentTitle = element('community-consent-title');
    const form = element('community-threshold-form');
    const thresholdLists = ['community-thresholds', 'community-consent-thresholds', 'community-stop-thresholds'];
    const thresholdRetry = element('community-consent-thresholds-retry');
    const participation = element('community-participation');
    const status = element('community-settings-message');
    const retry = element('community-settings-retry');
    const consentStatus = element('community-consent-message');
    const thresholdStatus = element('community-threshold-message');
    const personalTab = element('tab-settings-personal');
    const adminTab = element('tab-settings-admin');
    const adminPanel = element('settings-admin');
    const events = new AbortController();
    const listener = {signal: events.signal};
    const channel = typeof BroadcastChannel === 'function' ? new BroadcastChannel('networkmapper-community-settings') : null;
    const storageKey = 'networkmapper-community-settings-event';
    const formatDate = new Intl.DateTimeFormat('fr-CH', {dateStyle:'medium', timeStyle:'short'});
    let data, request, write, disposed = false, refreshAfterWrite = false;
    let settingsVisible = false, thresholdTimer, thresholdsFresh = false, adminDirty = false;

    function watchThresholds(refreshNow = false) {
      const visible = !disposed && !document.hidden && (settingsVisible || dialog.open || stopDialog.open);
      if (!visible) {
        clearInterval(thresholdTimer);
        thresholdTimer = null;
        return;
      }
      if (!thresholdTimer) thresholdTimer = setInterval(() => refresh(), 45_000);
      if (refreshNow) refresh();
    }

    function setSettingsVisible(visible) {
      if (settingsVisible === visible) return;
      settingsVisible = visible;
      watchThresholds(visible);
    }

    function refreshOpenedDialog() {
      request?.abort();
      request = null;
      thresholdsFresh = false;
      watchThresholds(true);
    }

    function renderThresholds() {
      const thresholds = data?.thresholds;
      const effective = thresholds ? Math.max(thresholds.operator, thresholds.period, thresholds.operatorPeriod) : null;
      const rows = [...thresholdFields.map(([key, label]) => [label, thresholds?.[key]]),
        ['Minimum effectif · opérateur sur une période', effective]];
      for (const id of thresholdLists) {
        const target = element(id);
        const next = [];
        for (const [label, number] of rows) {
          const term = document.createElement('dt');
          term.textContent = label;
          const value = document.createElement('dd');
          value.textContent = number ?? 'Indisponible';
          next.push(term, value);
        }
        target.replaceChildren(...next);
        element(id + '-status').textContent = thresholdsFresh ? ''
          : request ? 'Vérification des seuils…'
          : thresholds ? 'Derniers seuils connus. Actualisation indisponible.' : 'Seuils indisponibles.';
      }
      thresholdRetry.hidden = thresholdsFresh || Boolean(request || write);
    }

    function feedback(target, message = '') {
      target.textContent = message;
      target.hidden = !message;
    }

    function selectSettingsTab(tab, focus = false) {
      for (const candidate of [personalTab, adminTab]) {
        const selected = candidate === tab;
        candidate.setAttribute('aria-selected', String(selected));
        candidate.tabIndex = selected ? 0 : -1;
        element(candidate.getAttribute('aria-controls')).hidden = !selected;
      }
      if (focus) tab.focus();
      onTabChange();
    }

    for (const tab of [personalTab, adminTab]) {
      tab.addEventListener('click', () => selectSettingsTab(tab), listener);
      tab.addEventListener('keydown', event => {
        if (adminTab.hidden || !['ArrowLeft', 'ArrowRight', 'Home', 'End'].includes(event.key)) return;
        event.preventDefault();
        const next = event.key === 'Home' ? personalTab
          : event.key === 'End' ? adminTab : tab === personalTab ? adminTab : personalTab;
        selectSettingsTab(next, true);
      }, listener);
    }

    function render(updateThresholds = true) {
      const suspended = data?.participation === 'suspended';
      button.hidden = !data;
      button.disabled = Boolean(write);
      withdrawSuspended.hidden = !suspended;
      withdrawSuspended.disabled = Boolean(write);
      suspend.disabled = withdraw.disabled = stopCancel.disabled = Boolean(write);
      retry.hidden = thresholdsFresh || Boolean(request || write);
      confirmation.disabled = !acknowledgement.checked || !thresholdsFresh || Boolean(request || write);
      acknowledgement.disabled = !thresholdsFresh || Boolean(request || write);
      form.querySelector('button').disabled = Boolean(write);
      participation.textContent = !data ? 'Chargement des paramètres…'
        : suspended ? 'Participation suspendue depuis le ' + formatDate.format(data.suspendedAtMs) +
          '. Seules les mesures déjà admissibles à cette date restent dans les agrégats. Aucun trajet nouveau ou importé depuis cette date n’est ajouté. Vous n’avez plus accès aux vues communautaires.'
        : !data.enabled ? 'Participation désactivée. Vos mesures restent privées.'
        : data.access ? 'Participation active. La carte Communauté inclut vos contributions.'
        : 'Participation activée. La carte Communauté sera disponible dès votre premier trajet admissible.';
      if (data) button.textContent = data.enabled ? 'Arrêter de participer' : suspended ? 'Reprendre ma participation' : 'Participer';
      renderThresholds();
      const admin = data?.admin === true;
      if (!admin) {
        const focusInAdmin = document.activeElement === adminTab || adminPanel.contains(document.activeElement);
        selectSettingsTab(personalTab, focusInAdmin);
        form.reset();
        adminDirty = false;
        feedback(thresholdStatus);
        thresholdStatus.classList.remove('threshold-success');
      }
      adminTab.hidden = !admin;
      if (admin && updateThresholds && !adminDirty) {
        for (const [key] of thresholdFields) form.elements.namedItem(key).value = data.thresholds[key];
      }
    }

    function accept(next) {
      if (!next || typeof next.enabled !== 'boolean' || typeof next.eligible !== 'boolean'
          || typeof next.access !== 'boolean' || !thresholdFields.every(([key]) =>
            Number.isSafeInteger(next.thresholds?.[key]) && next.thresholds[key] >= 1)) {
        throw new Error('Les paramètres communautaires sont indisponibles.');
      }
      const changed = data && thresholdFields.some(([key]) => data.thresholds[key] !== next.thresholds[key]);
      if (changed && dialog.open) {
        acknowledgement.checked = false;
        feedback(consentStatus, 'Les seuils ont changé. Vérifiez les valeurs et confirmez votre accord.');
      }
      thresholdsFresh = true;
      const participation = next.participation ?? (next.enabled ? 'active' : 'off');
      if (!['active','off','suspended'].includes(participation) ||
          (participation === 'suspended' && !Number.isSafeInteger(next.suspendedAtMs))) {
        throw new Error('L’état de participation est indisponible.');
      }
      data = {...next, participation, enabled: participation === 'active' && next.enabled,
        access: participation === 'active' && next.enabled && next.eligible && next.access};
      render();
      onSettings(data);
      return data;
    }

    function fail(error, target) {
      if (error.status === 401) onUnauthorized(error);
      else feedback(target, error.message);
    }

    function refresh() {
      if (disposed) return Promise.resolve(null);
      if (write) return write.promise;
      if (request) return request.promise;
      const controller = new AbortController();
      request = controller;
      feedback(status);
      render(false);
      controller.promise = api('community/settings', {signal: controller.signal})
        .then(next => !disposed && request === controller ? accept(next) : null)
        .catch(error => {
          if (disposed || request !== controller || error.name === 'AbortError') return null;
          thresholdsFresh = false;
          acknowledgement.checked = false;
          onSettings(data ? {...data, access:false} : null);
          render(false);
          if (!data) participation.textContent = 'Impossible de charger les paramètres de participation.';
          fail(error, status);
          return null;
        }).finally(() => {
          if (request === controller) {
            request = null;
            render(false);
          }
        });
      return controller.promise;
    }

    function broadcast(revoked) {
      const type = revoked ? 'revoked' : 'changed';
      if (channel) channel.postMessage(type);
      else {
        try { localStorage.setItem(storageKey, type + ':' + crypto.randomUUID()); } catch { /* Storage can be unavailable. */ }
      }
    }

    function update(path, payload, target) {
      if (write || disposed) return;
      request?.abort();
      request = null;
      onInvalidate();
      const revoking = payload.action === 'suspend' || payload.action === 'withdraw';
      if (revoking) onSettings({...data, access:false});
      const controller = new AbortController();
      write = controller;
      feedback(target);
      render(false);
      controller.promise = api(path, {method: 'PUT', signal: controller.signal, body: JSON.stringify(payload)})
        .then(next => {
          if (disposed || write !== controller) return null;
          if (target === thresholdStatus) adminDirty = false;
          accept(refreshAfterWrite ? {...next, access:false} : next);
          if (dialog.open) dialog.close();
          if (stopDialog.open) stopDialog.close();
          if (target === thresholdStatus) {
            thresholdStatus.classList.add('threshold-success');
            feedback(target, 'Seuils enregistrés.');
          }
          broadcast(revoking);
          return data;
        }).catch(error => {
          if (disposed || write !== controller || error.name === 'AbortError') return null;
          if (target === thresholdStatus && error.status === 403) {
            data = {...data, admin: false};
            render(false);
            feedback(status, 'Les droits d’administration ne sont plus disponibles.');
            return null;
          }
          if (payload.action === 'enable' && error.status === 409) {
            thresholdsFresh = false;
            acknowledgement.checked = false;
            refreshAfterWrite = true;
            feedback(consentStatus, 'Les seuils ont changé. Consultez les valeurs actualisées puis confirmez à nouveau votre accord.');
          } else fail(error, target);
          return null;
        }).finally(() => {
          if (write === controller) {
            write = null;
            render(false);
            if (refreshAfterWrite) {
              refreshAfterWrite = false;
              refresh();
            }
          }
        });
      return controller.promise;
    }

    function changed(revoked) {
      onInvalidate();
      if (revoked && data) onSettings({...data, access:false});
      if (write) {
        refreshAfterWrite = true;
        return;
      }
      request?.abort();
      request = null;
      refresh();
    }

    if (channel) channel.addEventListener('message', event => changed(event.data === 'revoked'), listener);
    else window.addEventListener('storage', event => {
      if (event.key === storageKey) changed(event.newValue?.startsWith('revoked:'));
    }, listener);
    retry.addEventListener('click', refresh, listener);
    thresholdRetry.addEventListener('click', refresh, listener);
    window.addEventListener('focus', () => watchThresholds(true), listener);
    document.addEventListener('visibilitychange', () => watchThresholds(true), listener);
    dialog.addEventListener('close', () => watchThresholds(), listener);
    stopDialog.addEventListener('close', () => watchThresholds(), listener);
    form.addEventListener('input', () => { adminDirty = true; }, listener);
    button.addEventListener('click', () => {
      if (!data || write) return;
      if (data.enabled) openStop(false);
      else {
        const resumed = data.participation === 'suspended';
        consentTitle.textContent = resumed ? 'Reprendre la participation sur toutes vos mesures ?' : 'Participer à la communauté ?';
        confirmation.textContent = resumed ? 'Reprendre ma participation' : 'Activer ma participation';
        acknowledgement.checked = false;
        feedback(consentStatus);
        render(false);
        dialog.showModal();
        dialog.scrollTop = 0;
        refreshOpenedDialog();
      }
    }, listener);
    function openStop(suspended) {
      if (!data || write) return;
      element('community-suspend-option').hidden = suspended;
      element('community-stop-title').textContent = suspended ? 'Retirer les mesures conservées ?' : 'Arrêter de participer';
      feedback(stopStatus);
      stopDialog.showModal();
      stopDialog.scrollTop = 0;
      refreshOpenedDialog();
    }
    withdrawSuspended.addEventListener('click', () => openStop(true), listener);
    suspend.addEventListener('click', () => {
      if (stopDialog.open && data?.enabled) update('community/settings', {action:'suspend'}, stopStatus);
    }, listener);
    withdraw.addEventListener('click', () => {
      if (stopDialog.open && data && data.participation !== 'off') update('community/settings', {action:'withdraw'}, stopStatus);
    }, listener);
    stopDialog.addEventListener('cancel', event => { if (write) event.preventDefault(); }, listener);
    acknowledgement.addEventListener('change', () => render(false), listener);
    confirmation.addEventListener('click', () => {
      if (!dialog.open || !acknowledgement.checked || !thresholdsFresh || request || write) return;
      const expectedThresholds = Object.fromEntries(thresholdFields.map(([key]) => [key, data.thresholds[key]]));
      update('community/settings', {action:'enable', expectedThresholds}, consentStatus);
    }, listener);
    form.addEventListener('submit', event => {
      event.preventDefault();
      if (data?.admin !== true || adminPanel.hidden || write || !form.reportValidity()) return;
      const thresholds = Object.fromEntries(thresholdFields.map(([key]) =>
        [key, form.elements.namedItem(key).valueAsNumber]));
      thresholdStatus.classList.remove('threshold-success');
      update('community/thresholds', thresholds, thresholdStatus);
    }, listener);
    feedback(status);
    feedback(thresholdStatus);
    render();

    return {
      refresh, setSettingsVisible,
      dispose() {
        disposed = true;
        watchThresholds();
        thresholdsFresh = false;
        request?.abort();
        write?.abort();
        events.abort();
        channel?.close();
        if (dialog.open) dialog.close();
        if (stopDialog.open) stopDialog.close();
        acknowledgement.checked = false;
        data = null;
        render();
      },
    };
  }

  return {create};
})();
