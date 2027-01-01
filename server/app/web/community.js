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
    const list = element('community-thresholds');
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
      retry.hidden = Boolean(data) || Boolean(request || write);
      confirmation.disabled = !acknowledgement.checked || Boolean(write);
      acknowledgement.disabled = Boolean(write);
      form.querySelector('button').disabled = Boolean(write);
      participation.textContent = !data ? 'Chargement des paramètres…'
        : suspended ? 'Participation suspendue depuis le ' + formatDate.format(data.suspendedAtMs) +
          '. Seules les mesures déjà admissibles à cette date restent dans les agrégats. Aucun trajet nouveau ou importé depuis cette date n’est ajouté. Vous n’avez plus accès aux vues communautaires.'
        : !data.enabled ? 'Participation désactivée. Vos mesures restent privées.'
        : data.access ? 'Participation active. La carte Communauté inclut vos contributions.'
        : 'Participation activée. La carte Communauté sera disponible dès votre premier trajet admissible.';
      if (data) button.textContent = data.enabled ? 'Arrêter de participer' : suspended ? 'Reprendre ma participation' : 'Participer';
      element('community-thresholds-panel').hidden = !data;
      const admin = data?.admin === true;
      if (!admin) {
        const focusInAdmin = document.activeElement === adminTab || adminPanel.contains(document.activeElement);
        selectSettingsTab(personalTab, focusInAdmin);
        form.reset();
        feedback(thresholdStatus);
        thresholdStatus.classList.remove('threshold-success');
      }
      adminTab.hidden = !admin;
      if (!data) list.replaceChildren();
      if (data && updateThresholds) {
        list.replaceChildren();
        for (const [key, label] of thresholdFields) {
          if (admin) form.elements.namedItem(key).value = data.thresholds[key];
          const term = document.createElement('dt');
          term.textContent = label;
          const value = document.createElement('dd');
          value.textContent = data.thresholds[key];
          list.append(term, value);
        }
      }
    }

    function accept(next) {
      if (!next || typeof next.enabled !== 'boolean' || typeof next.eligible !== 'boolean'
          || typeof next.access !== 'boolean' || !thresholdFields.every(([key]) =>
            Number.isSafeInteger(next.thresholds?.[key]) && next.thresholds[key] >= 1)) {
        throw new Error('Les paramètres communautaires sont indisponibles.');
      }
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
          data = null;
          onSettings(null);
          render(false);
          participation.textContent = 'Impossible de charger les paramètres de participation.';
          fail(error, status);
          return null;
        }).finally(() => {
          if (request === controller) {
            request = null;
            retry.hidden = Boolean(data);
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
          fail(error, target);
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
      }
    }, listener);
    function openStop(suspended) {
      if (!data || write) return;
      element('community-suspend-option').hidden = suspended;
      element('community-stop-title').textContent = suspended ? 'Retirer les mesures conservées ?' : 'Arrêter de participer';
      feedback(stopStatus);
      stopDialog.showModal();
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
      if (!dialog.open || !acknowledgement.checked || write) return;
      update('community/settings', {action:'enable'}, consentStatus);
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
      refresh,
      dispose() {
        disposed = true;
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
