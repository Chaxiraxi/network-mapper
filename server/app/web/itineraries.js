'use strict';

const itineraryViews = (() => {
  const date = new Intl.DateTimeFormat('fr-CH', {dateStyle: 'medium'});
  const dateTime = new Intl.DateTimeFormat('fr-CH', {dateStyle: 'medium', timeStyle: 'short'});
  function endpointName(group, end) {
    const city = (end ? group.endCity : group.startCity)?.trim();
    return city && (end ? group.endCityNearby : group.startCityNearby) ? 'près de ' + city : city;
  }

  function directionName(group, reverse = false) {
    const start = endpointName(group, reverse);
    const end = endpointName(group, !reverse);
    if (start && end && start === end) return start + ' · trajet local';
    if (start || end) return (start || 'Départ inconnu') + ' → ' + (end || 'Arrivée inconnue');
    return '';
  }

  function title(group) {
    return group.name?.trim() || directionName(group)
      || (group.start || group.end ? 'Ville de départ et d’arrivée inconnues' : 'Itinéraire sans tracé');
  }
  const count = (value, singular, plural = singular + 's') => value + ' ' + (value === 1 ? singular : plural);
  const counts = group => [count(group.trips, 'passage'), count(group.forwardTrips, 'aller'), count(group.reverseTrips, 'retour')].join(' · ');

  function draw(canvas, paths) {
    const tracks = (paths || []).filter(path => path.coordinates?.length > 1);
    const context = canvas.getContext('2d');
    if (!context) return false;
    canvas.width = 640;
    canvas.height = 220;
    if (!tracks.length) return false;
    const [latitude, longitude] = tracks[0].coordinates[0];
    const cos = Math.cos(latitude * Math.PI / 180);
    const shapes = tracks.map(track => ({direction: track.direction, points: track.coordinates.map(([lat, lon]) =>
      [((lon - longitude + 540) % 360 - 180) * cos, latitude - lat])}));
    const all = shapes.flatMap(shape => shape.points);
    const xs = all.map(point => point[0]), ys = all.map(point => point[1]);
    const left = Math.min(...xs), right = Math.max(...xs), top = Math.min(...ys), bottom = Math.max(...ys);
    const scale = Math.min(590 / (right - left || .00001), 174 / (bottom - top || .00001));
    const palette = getComputedStyle(canvas);
    for (const shape of shapes) {
      context.strokeStyle = palette.getPropertyValue(shape.direction === 'reverse' ? '--itinerary-return' : '--accent').trim();
      context.lineWidth = 6;
      context.lineCap = 'round';
      context.lineJoin = 'round';
      context.setLineDash(shape.direction === 'reverse' ? [13, 10] : []);
      context.beginPath();
      for (const [i, [x, y]] of shape.points.entries()) {
        context[i ? 'lineTo' : 'moveTo'](320 + (x - (left + right) / 2) * scale, 110 + (y - (top + bottom) / 2) * scale);
      }
      context.stroke();
    }
    return true;
  }

  function create({api, onError, openTrip}) {
    const element = id => document.getElementById(id);
    const list = element('itinerary-list');
    const detail = element('itinerary-detail');
    const history = element('itinerary-trips');
    const status = element('itinerary-status');
    const direction = element('itinerary-direction');
    const more = element('itinerary-more');
    const events = new AbortController();
    const compare = itineraryComparisons.create({api, onError, signal: events.signal});
    const previews = new Map();
    const selected = new Map();
    const dialog = element('itinerary-manage');
    const form = element('itinerary-manage-form');
    const name = element('itinerary-name');
    const target = element('itinerary-target');
    const targetDirection = element('itinerary-target-direction');
    const manageStatus = element('itinerary-manage-status');
    let unassigned = false, currentGroup, revision, action, managementRequest;
    let active = false, groupId, request, timer, next, preview, focusGroup;

    function cancel() {
      clearTimeout(timer);
      request?.abort();
      request = null;
    }
    function text(tag, value) {
      const node = document.createElement(tag);
      node.textContent = value;
      return node;
    }
    function renderGroup(group) {
      const item = document.createElement('li');
      const button = document.createElement('button');
      button.type = 'button';
      button.className = 'itinerary-card';
      button.dataset.group = group.id;
      const canvas = document.createElement('canvas');
      canvas.setAttribute('aria-hidden', 'true');
      button.append(canvas, text('strong', title(group)), text('span', counts(group)),
        text('span', 'Dernier passage · ' + date.format(group.lastMs)));
      item.append(button);
      list.append(item);
      canvas.hidden = !draw(canvas, group.paths);
      previews.set(canvas, group.paths);
      button.addEventListener('click', () => {
        focusGroup = group.id;
        groupId = group.id;
        direction.value = '';
        load(false);
        element('itinerary-detail-title').focus();
      });
    }
    function renderTrip(trip) {
      const item = document.createElement('li');
      const button = text('button', dateTime.format(trip.startedUtcMs) + (trip.direction
        ? ' · ' + (trip.direction === 'reverse' ? 'Retour' : 'Aller') : ''));
      button.type = 'button';
      button.className = 'trip-button';
      button.append(text('span', trip.device || (trip.status === 'interrupted' ? 'Interrompu' : 'Terminé')));
      button.addEventListener('click', () => openTrip(trip.uuid));
      item.className = 'itinerary-trip-row';
      const check = document.createElement('input');
      check.type = 'checkbox';
      check.checked = selected.has(trip.uuid);
      check.setAttribute('aria-label', 'Sélectionner le trajet du ' + dateTime.format(trip.startedUtcMs));
      check.addEventListener('change', () => {
        if (check.checked) selected.set(trip.uuid, trip.direction || 'forward');
        else selected.delete(trip.uuid);
        renderSelection();
      });
      item.append(check, button);
      history.append(item);
    }
    function renderSelection() {
      element('itinerary-rename').disabled = !currentGroup;
      element('itinerary-merge').disabled = !currentGroup;
      element('itinerary-selection').textContent = selected.size
        ? count(selected.size, 'trajet sélectionné', 'trajets sélectionnés') : '';
      element('itinerary-split').disabled = !selected.size || selected.size >= (currentGroup?.trips ?? 0);
      element('itinerary-reassign').disabled = !selected.size;
      element('itinerary-create').disabled = !selected.size;
    }
    async function load(append) {
      cancel();
      if (!active) return;
      const token = new AbortController();
      request = token;
      const params = new URLSearchParams({offset: append ? next : 0, limit: 12});
      if (groupId && direction.value) params.set('direction', direction.value);
      const showingDetail = Boolean(groupId || unassigned);
      if (!groupId) compare.show(null);
      else if (!append) compare.pause();
      list.hidden = showingDetail;
      detail.hidden = !showingDetail;
      element('itinerary-unassigned').hidden = showingDetail;
      for (const id of ['itinerary-rename','itinerary-merge','itinerary-split','itinerary-direction-field']) element(id).hidden = unassigned;
      element('itinerary-create').hidden = !unassigned;
      if (!append && showingDetail) {
        selected.clear();
        currentGroup = null;
        renderSelection();
        history.replaceChildren();
        element('itinerary-counts').textContent = '';
        element('itinerary-detail-title').textContent = unassigned ? 'Trajets non classés' : 'Détail de l’itinéraire';
        element('itinerary-map').hidden = true;
        element('itinerary-no-map').hidden = true;
        preview = null;
      }
      more.hidden = true;
      status.textContent = showingDetail ? 'Chargement des trajets…' : 'Chargement des itinéraires…';
      try {
        const data = await api('itineraries' + (unassigned ? '/unassigned' : groupId ? '/' + encodeURIComponent(groupId) : '') + '?' + params,
          {signal: token.signal});
        if (request !== token || !active) return;
        if (append && revision !== data.revision) {
          load(false);
          return;
        }
        next = data.nextOffset;
        revision = data.revision;
        more.hidden = next == null;
        if (groupId) {
          currentGroup = data.group;
          compare.show(data.group, revision);
          element('itinerary-detail-title').textContent = title(data.group);
          element('itinerary-counts').textContent = counts(data.group);
          const forwardLabel = directionName(data.group);
          const reverseLabel = directionName(data.group, true);
          for (const select of [direction, element('itinerary-comparison-direction')]) {
            select.options[1].textContent = forwardLabel ? 'Aller · ' + forwardLabel : 'Aller';
            select.options[2].textContent = reverseLabel ? 'Retour · ' + reverseLabel : 'Retour';
          }
          preview = data.paths;
          const canvas = element('itinerary-map');
          canvas.hidden = !draw(canvas, preview);
          element('itinerary-no-map').hidden = !canvas.hidden;
          for (const trip of data.trips) renderTrip(trip);
          renderSelection();
          status.textContent = history.children.length ? '' : 'Aucun passage pour ce sens.';
        } else if (unassigned) {
          for (const trip of data.trips) renderTrip(trip);
          renderSelection();
          status.textContent = history.children.length ? 'Ces trajets peuvent être classés même si le GPS est incomplet.' : 'Aucun trajet non classé.';
        } else {
          if (!append) {
            list.replaceChildren();
            previews.clear();
          }
          for (const group of data.groups) renderGroup(group);
          status.textContent = data.indexing ? 'Préparation des itinéraires…'
            : list.children.length ? (data.unassignedTrips ? count(data.unassignedTrips, 'trajet sans groupe', 'trajets sans groupe') + ' dans l’historique.' : '')
            : 'Aucun itinéraire fréquent pour le moment. Vos trajets restent accessibles dans l’historique.';
          if (data.indexing && !append) timer = setTimeout(() => load(false), 1200);
          if (focusGroup) {
            Array.from(list.querySelectorAll('button')).find(button => button.dataset.group === focusGroup)?.focus();
            focusGroup = null;
          }
        }
      } catch (error) {
        if (request === token && !token.signal.aborted) {
          if (groupId && error.status === 404) { groupId = null; load(false); }
          else onError(error, status);
        }
      }
    }
    function closeManagement() {
      managementRequest?.abort();
      managementRequest = null;
      action = null;
      if (dialog.open) dialog.close();
    }
    async function manage(nextAction) {
      if (!active || revision == null || dialog.open) return;
      if (['rename','merge','split'].includes(nextAction) && !currentGroup) return;
      if (['split','reassign','create'].includes(nextAction) && !selected.size) return;
      action = nextAction;
      const usesName = ['rename','split','create'].includes(action);
      const usesTarget = ['merge','reassign'].includes(action);
      element('itinerary-manage-title').textContent = ({
        rename:'Renommer l’itinéraire', merge:'Fusionner deux itinéraires', split:'Séparer les trajets sélectionnés',
        reassign:'Réaffecter les trajets sélectionnés', create:'Créer un itinéraire',
      })[action];
      element('itinerary-manage-description').textContent = action === 'merge'
        ? 'Tous les trajets de cet itinéraire rejoindront le groupe choisi et ce groupe source disparaîtra. Vérifiez le sens avant de confirmer.'
        : action === 'rename' ? 'Laissez le champ vide pour rétablir le nom automatique.' : count(selected.size, 'trajet sélectionné', 'trajets sélectionnés');
      element('itinerary-name-field').hidden = !usesName;
      name.required = usesName && action !== 'rename';
      name.value = action === 'rename' ? currentGroup.name || '' : '';
      element('itinerary-target-field').hidden = !usesTarget;
      target.required = usesTarget;
      target.replaceChildren(new Option('Choisir un groupe', ''));
      element('itinerary-target-direction-field').hidden = action === 'rename';
      if (action === 'merge') targetDirection.replaceChildren(new Option('Garder les sens actuels','keep'), new Option('Inverser aller et retour','reverse'));
      else targetDirection.replaceChildren(...(unassigned ? [] : [new Option('Garder les sens actuels','keep')]),
        new Option('Tous en aller','forward'), new Option('Tous en retour','reverse'));
      manageStatus.textContent = '';
      element('itinerary-manage-confirm').disabled = usesTarget;
      dialog.showModal();
      if (usesName) name.focus();
      if (!usesTarget) return;
      const token = new AbortController();
      managementRequest = token;
      try {
        if (action === 'reassign' && !unassigned) target.add(new Option('Trajets non classés', '__unassigned'));
        let offset = 0;
        while (offset !== null) {
          const data = await api('itineraries?limit=50&offset=' + offset, {signal: token.signal});
          if (managementRequest !== token) return;
          for (const group of data.groups) if (group.id !== groupId) target.add(new Option(title(group), group.id));
          if (data.nextOffset !== null && !(data.nextOffset > offset)) break;
          offset = data.nextOffset;
        }
        if (target.options.length === 1) manageStatus.textContent = 'Aucun groupe de destination disponible.';
        else element('itinerary-manage-confirm').disabled = false;
      } catch (error) {
        if (managementRequest === token && !token.signal.aborted) onError(error, manageStatus);
      }
    }
    async function submitManagement(event) {
      event.preventDefault();
      if (!action || !active || !form.reportValidity()) return;
      const confirm = element('itinerary-manage-confirm');
      if (confirm.disabled) return;
      const chosen = action;
      const payload = {action: chosen, revision};
      if (chosen === 'rename' || chosen === 'split') payload.groupId = groupId;
      if (['rename','split','create'].includes(chosen)) payload.name = name.value.trim();
      if (chosen === 'merge') {
        payload.groupId = target.value;
        payload.sourceGroupId = groupId;
        payload.reverse = targetDirection.value === 'reverse';
      }
      if (chosen === 'reassign') payload.groupId = target.value === '__unassigned' ? '' : target.value;
      if (['split','reassign','create'].includes(chosen)) payload.trips = Array.from(selected,
        ([uuid, original]) => ({uuid, direction: targetDirection.value === 'keep' ? original : targetDirection.value}));
      const token = new AbortController();
      managementRequest?.abort();
      managementRequest = token;
      confirm.disabled = true;
      try {
        const result = await api('itineraries/actions', {method: 'POST', body: JSON.stringify(payload), signal: token.signal});
        if (managementRequest !== token || !active) return;
        closeManagement();
        groupId = result.groupId || null;
        unassigned = !groupId && chosen === 'reassign';
        direction.value = '';
        load(false);
      } catch (error) {
        if (managementRequest !== token || token.signal.aborted) return;
        if (error.status === 409) {
          manageStatus.textContent = 'Les itinéraires ont changé. Fermez cette fenêtre et sélectionnez à nouveau les trajets.';
          load(false);
        } else {
          onError(error, manageStatus);
          confirm.disabled = false;
        }
      }
    }
    element('itinerary-refresh').addEventListener('click', () => load(false), {signal: events.signal});
    element('itinerary-back').addEventListener('click', () => { groupId = null; unassigned = false; load(false); }, {signal: events.signal});
    element('itinerary-unassigned').addEventListener('click', () => { groupId = null; unassigned = true; load(false); }, {signal: events.signal});
    for (const item of ['rename','merge','split','reassign','create']) {
      element('itinerary-' + item).addEventListener('click', () => manage(item), {signal: events.signal});
    }
    form.addEventListener('submit', submitManagement, {signal: events.signal});
    dialog.addEventListener('close', () => { if (action && !dialog.open) closeManagement(); }, {signal: events.signal});
    element('itinerary-manage-cancel').addEventListener('click', closeManagement, {signal: events.signal});
    direction.addEventListener('change', () => load(false), {signal: events.signal});
    more.addEventListener('click', () => load(true), {signal: events.signal});
    window.addEventListener('networkmapper-themechange', () => {
      for (const [canvas, paths] of previews) draw(canvas, paths);
      if (preview) draw(element('itinerary-map'), preview);
    }, {signal: events.signal});
    return {
      setVisible(nextVisible) {
        if (active === nextVisible) return;
        active = nextVisible;
        if (active) load(false);
        else { cancel(); closeManagement(); compare.pause(); }
      },
      refresh() { if (active) load(false); },
      dispose() {
        active = false;
        cancel();
        closeManagement();
        compare.show(null);
        selected.clear();
        events.abort();
        previews.clear();
        list.replaceChildren();
        history.replaceChildren();
        status.textContent = '';
        element('itinerary-detail-title').textContent = '';
        element('itinerary-counts').textContent = '';
        element('itinerary-map').width = 0;
        detail.hidden = true;
      },
    };
  }
  return {create};
})();
