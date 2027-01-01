'use strict';

const itineraryViews = (() => {
  const date = new Intl.DateTimeFormat('fr-CH', {dateStyle: 'medium'});
  const dateTime = new Intl.DateTimeFormat('fr-CH', {dateStyle: 'medium', timeStyle: 'short'});
  const coordinate = new Intl.NumberFormat('fr-CH', {maximumFractionDigits: 3});
  const spot = point => point?.length === 2 ? point.map(value => coordinate.format(value)).join(' / ') : 'Position inconnue';
  const title = group => spot(group.start) + ' → ' + spot(group.end);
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
    const previews = new Map();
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
      const button = text('button', dateTime.format(trip.startedUtcMs) + ' · ' + (trip.direction === 'reverse' ? 'Retour' : 'Aller'));
      button.type = 'button';
      button.className = 'trip-button';
      button.append(text('span', trip.device || (trip.status === 'interrupted' ? 'Interrompu' : 'Terminé')));
      button.addEventListener('click', () => openTrip(trip.uuid));
      item.append(button);
      history.append(item);
    }
    async function load(append) {
      cancel();
      if (!active) return;
      const token = new AbortController();
      request = token;
      const params = new URLSearchParams({offset: append ? next : 0, limit: 12});
      if (groupId && direction.value) params.set('direction', direction.value);
      list.hidden = Boolean(groupId);
      detail.hidden = !groupId;
      if (!append && groupId) {
        history.replaceChildren();
        element('itinerary-counts').textContent = '';
        element('itinerary-detail-title').textContent = 'Détail de l’itinéraire';
        element('itinerary-map').hidden = true;
        element('itinerary-no-map').hidden = true;
        preview = null;
      }
      more.hidden = true;
      status.textContent = groupId ? 'Chargement des passages…' : 'Chargement des itinéraires…';
      try {
        const data = await api('itineraries' + (groupId ? '/' + encodeURIComponent(groupId) : '') + '?' + params,
          {signal: token.signal});
        if (request !== token || !active) return;
        next = data.nextOffset;
        more.hidden = next == null;
        if (groupId) {
          element('itinerary-detail-title').textContent = title(data.group);
          element('itinerary-counts').textContent = counts(data.group);
          preview = data.paths;
          const canvas = element('itinerary-map');
          canvas.hidden = !draw(canvas, preview);
          element('itinerary-no-map').hidden = !canvas.hidden;
          for (const trip of data.trips) renderTrip(trip);
          status.textContent = history.children.length ? '' : 'Aucun passage pour ce sens.';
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
    element('itinerary-refresh').addEventListener('click', () => load(false), {signal: events.signal});
    element('itinerary-back').addEventListener('click', () => { groupId = null; load(false); }, {signal: events.signal});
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
        else cancel();
      },
      refresh() { if (active) load(false); },
      dispose() {
        active = false;
        cancel();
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
