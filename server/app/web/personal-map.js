'use strict';

const personalMaps = (() => {
  const idleDelay = 180;
  const cacheLimit = 32;
  const paletteNames = ['--zone-clear', '--zone-low', '--zone-medium', '--zone-high', '--zone-severe', '--zone-unknown'];
  const qualityPalette = ['--quality-poor', '--quality-fair', '--quality-good', '--quality-high', '--quality-none'];
  const formatCount = new Intl.NumberFormat('fr-CH');
  const formatMeasurement = new Intl.NumberFormat('fr-CH', {maximumFractionDigits: 1});
  const percent = new Intl.NumberFormat('fr-CH', {style: 'percent', maximumFractionDigits: 1});
  const maxLatitude = 85.05112878;
  const pathBandErrors = new Set([
    'bande de tracés hors emprise', 'bande de tracés invalide', 'bandes de tracés superposées',
    'version ou nombre de bandes de tracés invalide', 'version de bandes de tracés invalide',
  ]);

  function category(rate) {
    if (!Number.isFinite(rate)) return 5;
    if (rate === 0) return 0;
    if (rate <= .05) return 1;
    if (rate <= .15) return 2;
    if (rate <= .30) return 3;
    return 4;
  }

  function rateText(rate) {
    if (!Number.isFinite(rate)) return 'Indisponible';
    return rate > 0 && rate < .001 ? 'Moins de ' + percent.format(.001) : percent.format(rate);
  }

  function scoreText(value) {
    return Number.isFinite(value) ? formatMeasurement.format(value) + '/100' : 'Pas de note';
  }

  function scoreBand(value) {
    return Number.isFinite(value) ? Math.min(3, Math.max(0, Math.floor(value / 25))) : 4;
  }

  function recurrence(cell) {
    return formatCount.format(cell.affectedTrips) + ' sur ' + formatCount.format(cell.trips);
  }

  function publicCell({id, bounds, geometry, observedMs, outageMs, rate, meanTripRate, trips, affectedTrips, accounts, historical, lowReliability, windowStartMs, windowEndMs, quality}) {
    const result = {id, bounds, geometry, observedMs, outageMs, rate, meanTripRate, trips, affectedTrips, accounts, historical, lowReliability, windowStartMs, windowEndMs};
    if (Number.isFinite(quality?.score) && quality.score >= 0 && quality.score <= 100) {
      result.quality = {score:quality.score, partial:quality.partial === true, estimated:quality.estimated === true,
        availabilityOnly:quality.availabilityOnly === true};
    }
    return result;
  }

  function overlaps(a, b) {
    return a[0] < b[2] && a[2] > b[0] && a[1] < b[3] && a[3] > b[1];
  }

  function encloses(a, b) {
    const epsilon = .000001;
    return a[0] <= b[0] + epsilon && a[1] <= b[1] + epsilon &&
      a[2] >= b[2] - epsilon && a[3] >= b[3] - epsilon;
  }

  function viewport(map) {
    const bounds = map.getBounds();
    const west = bounds.getWest();
    const east = bounds.getEast();
    const clampLat = n => Math.max(-maxLatitude, Math.min(maxLatitude, n));
    const offset = 360 * Math.floor((map.getCenter().lng + 180) / 360);
    return [east - west >= 360 ? -180 : west - offset, clampLat(bounds.getSouth()),
      east - west >= 360 ? 180 : east - offset, clampLat(bounds.getNorth())];
  }

  function privateViewport(map, padding = 0) {
    const zoom = map.getZoom();
    const point = map.project(map.getCenter(), zoom);
    const snap = value => Math.round(value * 1024) / 1024;
    const center = L.point(snap(point.x), snap(point.y));
    const half = map.getSize().divideBy(2).add(L.point(padding, padding));
    const nw = map.unproject(center.subtract(half), zoom);
    const se = map.unproject(center.add(half), zoom);
    const world = se.lng - nw.lng >= 360;
    const offset = 360 * Math.floor((map.getCenter().lng + 180) / 360);
    return [world ? -180 : nw.lng - offset, Math.max(-maxLatitude, se.lat),
      world ? 180 : se.lng - offset, Math.min(maxLatitude, nw.lat)];
  }

  function nearestCopy(longitude, reference) {
    return longitude + 360 * Math.round((reference - longitude) / 360);
  }

  function shiftBounds(bounds, reference) {
    const middle = (bounds[0] + bounds[2]) / 2;
    const offset = nearestCopy(middle, reference) - middle;
    return [bounds[0] + offset, bounds[1], bounds[2] + offset, bounds[3]];
  }

  function geometry(paths, reference) {
    const result = {segments: [[], [], []]};
    for (const path of paths) {
      for (const segment of path.segments) {
        const style = segment.state === 'outage' ? 2 : 1;
        let previous;
        for (const [lat, lon] of segment.coordinates) {
          const point = [lat, nearestCopy(lon, previous ? previous[1] : reference)];
          if (previous) result.segments[style].push([previous, point]);
          previous = point;
        }
      }
    }
    return result;
  }

  function coverage(view, entries) {
    let missing = [view];
    const parts = [];
    for (const candidate of entries) {
      const shifted = shiftBounds(candidate.entry.bounds, (view[0] + view[2]) / 2);
      for (const turn of [0, -360, 360]) {
        const [west, south, east, north] = shifted;
        const box = [west + turn, south, east + turn, north];
        missing = missing.flatMap(area => {
          if (!overlaps(area, box)) return [area];
          const [left, bottom, right, top] = area;
          const cut = [Math.max(left, box[0]), Math.max(bottom, box[1]), Math.min(right, box[2]), Math.min(top, box[3])];
          parts.push({...candidate, bounds:cut});
          return [[left, bottom, cut[0], top], [cut[2], bottom, right, top],
            [cut[0], bottom, cut[2], cut[1]], [cut[0], cut[3], cut[2], top]]
            .filter(part => part[0] < part[2] && part[1] < part[3]);
        });
        if (!missing.length) return {parts, missing};
        if (parts.length + missing.length > 128) return {parts, missing, limited:true};
      }
    }
    return {parts, missing};
  }

  function emptyParts(candidates) {
    return candidates.flatMap(({key, entry}) => {
      const bounds = entry.data.emptyCoverage;
      if (!Array.isArray(bounds) || bounds.length > 16) return [];
      const {cacheScope, revision, resolution, pathVersion} = entry.data;
      const empty = {cacheScope, revision, resolution, pathVersion, paths:[], cells:[], pathsTruncated:false};
      return bounds.filter(box => Array.isArray(box) && box.length === 4 && box.every(Number.isFinite)
        && box[1] >= -90 && box[3] <= 90 && box[1] < box[3] && box[0] < box[2] && box[2] - box[0] <= 360)
        .map(box => ({key, entry:{bounds:box, data:empty}, empty:true}));
    });
  }

  function mergeAdjacentBounds(boxes) {
    const result = boxes.slice();
    for (let i = 0; i < result.length; i++) {
      const [west, south, east, north] = result[i];
      for (let j = i + 1; j < result.length; j++) {
        const [w, s, e, n] = result[j];
        const horizontal = south === s && north === n && (east === w || e === west);
        const vertical = west === w && east === e && (north === s || n === south);
        if (!horizontal && !vertical) continue;
        result[i] = [Math.min(west, w), Math.min(south, s), Math.max(east, e), Math.max(north, n)];
        result.splice(j, 1);
        i = -1;
        break;
      }
    }
    return result;
  }

  function projectablePathBand([west, south, east, north], map) {
    const a = map.project([south, west], 0), b = map.project([north, east], 0);
    // The server validates each Mercator box, including both sides of the antimeridian.
    const precision = 1e-12;
    const width = (b.x - a.x) / 256;
    if (width <= precision || (a.y - b.y) / 256 <= precision) return false;
    const start = a.x / 256 - Math.floor(a.x / 256);
    const overflow = start + width - 1;
    return overflow <= 0 || (overflow > precision && 1 - start > precision);
  }

  function budgetResolution(view, requested, hex, map) {
    const [west, south, east, north] = view;
    const start = ((west + 180) / 360 + 1) % 1;
    const width = (east - west) / 360;
    const columns = width >= 1 ? [[0, 1]] : start + width <= 1
      ? [[start, start + width]] : [[start, 1], [0, start + width - 1]];
    const top = Math.max(0, map.project([north, 0], 0).y / 256);
    const bottom = Math.min(1, map.project([south, 0], 0).y / 256);
    for (let z = requested; z > 0; z--) {
      const n = 2 ** z;
      const stride = Math.sqrt(3) / 2;
      const rows = hex ? Math.min(Math.floor((n + 1 / Math.sqrt(3)) / stride) + 1,
        Math.ceil((bottom - top) * n / stride) + 3) : Math.floor(bottom * n) - Math.floor(top * n) + 1;
      const count = columns.reduce((sum, [a, b]) => sum + rows * (hex ? Math.min(n, Math.ceil((b - a) * n) + 2)
        : Math.floor(b * n) - Math.floor(a * n) + 1), 0);
      if (count <= 1536) return z;
    }
    return 0;
  }

  function clipLine(a, b, box) {
    let start = 0, end = 1;
    const x = b.x - a.x, y = b.y - a.y;
    for (const [delta, distance] of [[-x, a.x - box[0]], [x, box[2] - a.x],
      [-y, a.y - box[1]], [y, box[3] - a.y]]) {
      if (delta < 0) start = Math.max(start, distance / delta);
      else if (delta > 0) end = Math.min(end, distance / delta);
      else if (distance < 0) return null;
      if (start >= end) return null;
    }
    return [L.point(a.x + x * start, a.y + y * start), L.point(a.x + x * end, a.y + y * end)];
  }

  function combinedPaths(parts, map) {
    const segments = [[], [], []];
    const seen = new Set();
    const sources = new Map();
    const reference = map.getCenter().lng;
    for (const {entry, bounds} of parts) {
      const [west, south, east, north] = shiftBounds(bounds, reference);
      const nw = map.project([north, west], 0), se = map.project([south, east], 0);
      const box = [nw.x, nw.y, se.x, se.y];
      if (!sources.has(entry)) {
        const source = entry.pathGeometry || geometry(entry.data.paths, reference);
        sources.set(entry, source.segments.map(group => group.map(line => line.map(point => map.project(point, 0)))));
      }
      for (const [state, lines] of sources.get(entry).entries()) {
        for (const [a, b] of lines) {
          const offset = 256 * Math.round((nw.x + se.x - a.x - b.x) / 512);
          const copies = se.x - nw.x > 128 ? [offset, offset - 256, offset + 256] : [offset];
          for (const wrap of copies) {
            const cut = wrap ? clipLine(L.point(a.x + wrap, a.y), L.point(b.x + wrap, b.y), box) : clipLine(a, b, box);
            if (!cut) continue;
            const key = state + ':' + cut.map(point => [point.x.toFixed(12), point.y.toFixed(12)].join(',')).sort().join(':');
            if (seen.has(key)) continue;
            seen.add(key);
            segments[state].push(cut.map(point => map.unproject(point, 0)));
          }
        }
      }
    }
    return {segments};
  }

  function create({map, api, onError, onCommunityDenied, onScopeChanged, formatDuration}) {
    const element = id => document.getElementById(id);
    const filterForm = element('map-filters');
    const deviceField = element('map-device-field');
    const indicator = element('map-indicator');
    const representation = element('map-representation');
    const showPaths = element('map-show-paths');
    const wantsPaths = () => !community() && (representation.value === 'traces' || showPaths.checked);
    let shownRepresentation = representation.value;
    let restoreTraces = false;
    let heatSamples = new Map();
    const personalTiles = mapTransport.create(api);
    const communityTiles = mapTransport.create(api);
    let indexingAttempts = 0;
    const device = element('map-device');
    const selectedDevices = new Set();
    let missingStyle = 'gray';
    let indicatorTouched = false;
    const deviceSummary = () => selectedDevices.size
      ? selectedDevices.size + (selectedDevices.size === 1 ? ' appareil' : ' appareils') : 'Tous les appareils';
    function renderDevices(devices) {
      for (const id of selectedDevices) if (!devices.some(item => item.id === id)) selectedDevices.delete(id);
      device.replaceChildren();
      for (const item of [{id:'', label:'Tous les appareils'}, ...devices]) {
        const label = document.createElement('label');
        const input = document.createElement('input');
        input.type = 'checkbox';
        input.value = item.id;
        input.checked = item.id ? selectedDevices.has(item.id) : !selectedDevices.size;
        label.append(input, item.id === 'unknown' ? 'Trajets non attribués' : item.label);
        device.append(label);
      }
      element('map-device-summary').textContent = deviceSummary();
    }
    function chooseDevices(event) {
      event.stopPropagation();
      const {value, checked} = event.target;
      if (!value) selectedDevices.clear();
      else if (!checked) selectedDevices.delete(value);
      else if (selectedDevices.size < 16) selectedDevices.add(value);
      element('map-device-message').textContent = checked && value && !selectedDevices.has(value) ? 'Maximum 16 appareils.' : '';
      const summary = element('map-device-summary');
      for (const input of device.querySelectorAll('input')) input.checked = input.value ? selectedDevices.has(input.value) : !selectedDevices.size;
      summary.textContent = deviceSummary();
      changeFilters();
    }
    device.addEventListener('change', chooseDevices);
    const operator = element('map-operator');
    const period = element('map-period');
    const from = element('map-from');
    const to = element('map-to');
    const filterStatus = element('map-filter-status');
    const status = element('map-status');
    const zonePanel = element('zone-panel');
    const selector = element('zone-select');
    const details = element('zone-details');
    const zoneStatus = element('zone-status');
    const deviceList = element('zone-devices');
    const pane = map.getPane('personalZones') || map.createPane('personalZones');
    pane.style.zIndex = '340';
    const cache = mapTransport.cache(cacheLimit, 16 * 1024 * 1024);
    let versionRequest, versionState, cacheScope;
    let previewFrame = 0;
    let active = false, shown = false, destroyed = false, moving = false, initialFit = true;
    let timer, catalogue, filterRequest, measureRequest, cellRequest, viewBeforeDetail;
    let revision, current, renderer, shapes, detachRoutes, selected, drawnWorld;
    let mode = 'personal', savedPersonal, personalCatalogue, communityPaused = false, pendingOperator = '';
    const zones = new Map();

    function community() { return mode === 'community'; }
    function visible() { return active && shown && !destroyed && !(community() && communityPaused); }

    function qualityMode() { return indicator.value === 'quality'; }
    const pickedRate = cell => indicator.value === 'mean' ? cell.meanTripRate : cell.rate;
    const periodDay = new Intl.DateTimeFormat('fr-CH', {dateStyle:'medium', timeZone:'UTC'});
    const passageDate = new Intl.DateTimeFormat('fr-CH', {dateStyle:'medium', timeStyle:'short'});

    function showIndicator() {
      const showsZones = visible() && representation.value !== 'traces';
      element('quality-legend').hidden = !showsZones || !qualityMode();
      const shared = community();
      const qualityTitle = shared ? 'Qualité communautaire' : 'Qualité absolue';
      element('quality-legend-title').textContent = qualityTitle + ' (/100)';
      element('quality-legend-title').parentElement.setAttribute('aria-label', qualityTitle + ' par zone sur 100');
      element('quality-method-personal').hidden = shared;
      element('quality-method-community').hidden = !shared;
      element('quality-legend-partial').textContent = shared ? 'Note partielle ou données insuffisantes' : 'Note partielle';
      element('quality-legend-estimated').textContent = shared ? 'Estimation ou historique' : 'Estimation';
      element('quality-legend-zone-tip').hidden = !shared;
      element('zone-rate-method').hidden = !showsZones || qualityMode();
      element('map-show-paths-field').hidden = community() || representation.value === 'traces';
      element('personal-route-legend').hidden = !wantsPaths();
      const name = indicator.value === 'mean' ? 'Moyenne des taux par trajet' : 'Temps sans Internet';
      element('zone-rate-legend-title').textContent = name;
      element('zone-legend').setAttribute('aria-label', name + ' par zone');
      element('zone-legend').hidden = !showsZones || qualityMode();
      const representationNote = representation.value === 'heat'
        ? 'Chaleur lissée entre zones mesurées. Valeur exacte à la sélection.'
        : representation.value === 'hex' ? 'Zones hexagonales' : 'Zones carrées';
      element('zone-representation-note').textContent = representationNote;
      element('quality-representation-note').textContent = representationNote;
    }

    function loadError(error, target) {
      if (community() && (error.status === 403 || error.status === 409)) onCommunityDenied();
      else onError(error, target);
    }

    function cellSummary(cell) {
      if (qualityMode()) {
        const quality = community() || cell.observedMs > 0 ? cell.quality : null;
        const labels = [scoreText(quality?.score)];
        if (quality?.partial) labels.push(quality.availabilityOnly ? 'Note partielle, disponibilité seule' : 'Note partielle');
        if (quality?.estimated) labels.push('Estimation');
        if (community() && cell.historical) labels.push('Historique');
        if (community() && cell.lowReliability) labels.push('Données insuffisantes');
        return labels.join(' · ');
      }
      const labels = [rateText(pickedRate(cell)), 'trajets touchés ' + recurrence(cell)];
      if (community() && cell.historical) labels.push('Historique');
      if (community() && cell.lowReliability) labels.push('Données insuffisantes');
      return labels.join(' · ');
    }

    function caption() {
      if (community()) return 'Agrégats des contributeurs, vous compris';
      return selectedDevices.size || operator.value || period.value ? 'Trajets filtrés' : 'Tous vos trajets';
    }

    function filters() {
      const params = new URLSearchParams();
      params.set('grid', representation.value === 'hex' ? 'hex' : 'square');
      if (qualityMode()) params.set('quality', '1');
      if (!community()) for (const id of Array.from(selectedDevices).sort()) params.append('deviceId', id);
      const chosenOperator = operator.value || (community() ? pendingOperator : '');
      if (chosenOperator) params.set('operator', chosenOperator);
      if (period.value === 'custom') {
        const asDate = input => input.value ? new Date(input.value + 'T00:00:00' + (community() ? 'Z' : '')) : null;
        const first = asDate(from);
        const last = asDate(to);
        if (first && last && first > last) return null;
        if (first) params.set('fromMs', first.getTime());
        if (last) {
          if (community()) last.setUTCDate(last.getUTCDate() + 1);
          else last.setDate(last.getDate() + 1);
          params.set('toMs', last.getTime());
        }
      } else if (period.value) {
        const first = new Date();
        if (community()) {
          first.setUTCHours(0, 0, 0, 0);
          first.setUTCDate(first.getUTCDate() - Number(period.value) + 1);
        } else {
          first.setHours(0, 0, 0, 0);
          first.setDate(first.getDate() - Number(period.value) + 1);
        }
        params.set('fromMs', first.getTime());
      }
      return params;
    }

    function cancelMeasure() {
      clearTimeout(timer);
      measureRequest?.abort();
      measureRequest = null;
    }

    function cancelCell() {
      cellRequest?.abort();
      cellRequest = null;
    }

    function clearSelection() {
      cancelCell();
      element('zone-personal-chart').replaceChildren();
      const zone = zones.get(selected);
      if (zone) {
        zone.shape.closeTooltip();
        zone.shape.setStyle(zoneStyle(zone.cell));
      }
      selected = null;
      selector.value = '';
      details.hidden = true;
      deviceList.replaceChildren();
      zoneStatus.textContent = '';
      renderQuality(null, 0, false);
      for (const id of ['zone-rate', 'zone-mean-rate', 'zone-observed', 'zone-outage', 'zone-recurrence', 'zone-accounts']) element(id).textContent = '';
    }

    function clearLayers() {
      heatSamples.clear();
      delete status.dataset.preview;
      selector.disabled = true;
      clearSelection();
      detachRoutes?.();
      detachRoutes = null;
      shapes?.remove();
      shapes = null;
      routeLayers.removeCanvas(renderer);
      renderer = null;
      current = null;
      zones.clear();
      selector.replaceChildren(new Option('Sélectionner une zone', ''));
      zonePanel.hidden = true;
    }

    function setOptions(select, options, allLabel) {
      const previous = select.value;
      select.replaceChildren(new Option(allLabel, ''), ...options.map(option => new Option(option.label, option.id)));
      if (Array.from(select.options).some(option => option.value === previous)) select.value = previous;
    }

    async function loadFilters() {
      if (!visible() || catalogue || filterRequest) return;
      const request = new AbortController();
      filterRequest = request;
      try {
        const data = await api((community() ? 'community/' : '') + 'map/filters', {signal: request.signal});
        if (!visible() || filterRequest !== request) return;
        const previous = filters()?.toString();
        if (!data.indexing) catalogue = data;
        if (!community()) renderDevices(data.devices);
        setOptions(operator, data.operators, 'Tous');
        if (community() && pendingOperator) {
          if (data.operators.some(option => option.id === pendingOperator)) operator.value = pendingOperator;
          pendingOperator = '';
        }
        if (filters()?.toString() !== previous) changeFilters();
      } catch (error) {
        if (filterRequest === request && error.name !== 'AbortError') {
          filterStatus.hidden = false;
          loadError(error, filterStatus);
        }
      } finally {
        if (filterRequest === request) filterRequest = null;
      }
    }

    function changeFilters(event) {
      if (event?.target === representation) {
        const before = shownRepresentation;
        shownRepresentation = representation.value;
        const square = value => value === 'square' || value === 'heat';
        if (square(before) && square(shownRepresentation)) { showIndicator(); recolor(); return; }
      }
      if (event?.target === indicator && !community()) indicatorTouched = true;
      indexingAttempts = 0;
      element('map-date-range').hidden = period.value !== 'custom';
      filterStatus.textContent = '';
      filterStatus.hidden = true;
      cancelMeasure();
      clearLayers();
      showIndicator();
      const selectedFilters = filters();
      element('trip-caption').textContent = caption();
      if (!selectedFilters) {
        filterStatus.textContent = 'La date de fin doit être égale ou postérieure à la date de début.';
        filterStatus.hidden = false;
        status.textContent = '';
        return;
      }
      if (visible()) {
        status.textContent = 'Chargement de la carte…';
        queue();
      }
    }

    function cached(view, resolution, filterKey) {
      const zoom = map.getZoom();
      const size = map.getSize();
      const hex = representation.value === 'hex';
      const effective = budgetResolution(view, resolution, hex, map);
      const candidates = [];
      for (const [key, entry] of cache.newest()) {
        if (entry.resolution !== resolution || entry.filterKey !== filterKey || entry.zoom !== zoom
            || entry.data.revision !== revision || entry.data.cacheScope !== cacheScope) continue;
        const covered = entry.data.transportVersion === 1
          ? entry.data.resolution === effective && entry.size.equals(size) && entry.bounds[0] <= view[0] && entry.bounds[1] <= view[1]
            && entry.bounds[2] >= view[2] && entry.bounds[3] >= view[3]
          : encloses(entry.bounds, view);
        if (covered) {
          cache.touch(key);
          return entry;
        }
        if (entry.data.transportVersion === 1 && entry.data.resolution === effective) candidates.push({key, entry});
      }
      const cover = coveredParts(view, candidates);
      if (!cover || cover.missing.length) return null;
      return assembleCached(view, privateViewport(map, 32), resolution, filterKey, cover.parts, true);
    }

    function coveredParts(view, candidates) {
      candidates.sort((a, b) => Number(Boolean(a.entry.data.pathsTruncated)) - Number(Boolean(b.entry.data.pathsTruncated)));
      return coverage(view, [...candidates, ...emptyParts(candidates)]);
    }

    function assembleCached(view, drawingBounds, resolution, filterKey, parts, touch) {
      const sources = new Set();
      const cells = new Map();
      for (const {key, entry} of parts) {
        if (sources.has(entry)) continue;
        sources.add(entry);
        if (touch) cache.touch(key);
        for (const cell of entry.data.cells) {
          if (!cells.has(cell.id) && routeLayers.cellVisible(cell, drawingBounds)) cells.set(cell.id, cell);
        }
      }
      const first = parts.find(part => !part.empty)?.entry || parts[0].entry;
      return {filterKey, resolution, zoom:map.getZoom(), size:map.getSize(), bounds:view, checkedExtent:false,
        pathGeometry: wantsPaths() ? combinedPaths(parts, map) : null,
        data:{...first.data, extent:first.data.extent || null, transportVersion:1, cells:Array.from(cells.values()), paths:[],
          pathsTruncated:Array.from(sources).some(entry => entry.data.pathsTruncated)}};
    }

    async function requestViewport() {
      if (!visible() || moving || (!community() && versionRequest)) return;
      const params = filters();
      if (!params) return;
      if (wantsPaths()) params.set('paths','1');
      const key = params.toString();
      const shared = community();
      const view = shared ? viewport(map) : privateViewport(map);
      const zoom = map.getZoom();
      const size = map.getSize();
      const resolution = Math.max(2, Math.min(22, Math.floor(zoom) + 3));
      if (!shared && current?.filterKey === key && current.resolution === resolution && current.zoom === zoom && !current.data.indexing
          && current.view?.every((coordinate, index) => coordinate === view[index])) {
        paint(current);
        return;
      }
      const hit = shared ? null : cached(view, resolution, key);
      if (hit) {
        paint(hit);
        return;
      }
      cancelMeasure();
      selector.disabled = true;
      clearSelection();
      const request = new AbortController();
      measureRequest = request;
      let bounds = view;
      if (!shared) {
        const hex = representation.value === 'hex';
        const target = budgetResolution(view, resolution, hex, map);
        for (const padding of [32, 2]) {
          const padded = privateViewport(map, padding);
          if (budgetResolution(padded, resolution, hex, map) === target) { bounds = padded; break; }
        }
        bounds = widenTowardsPrevious(bounds, view, resolution, hex, key);
      }
      params.set('resolution', resolution);
      params.set('bbox', bounds.join(','));
      const checkedExtent = !shared && initialFit;
      if (checkedExtent) params.set('includeExtent', '1');
      if (!shared) params.set('emptyProof', '1');
      let paths = !shared && wantsPaths()
        ? pathPlan(bounds, key, zoom, budgetResolution(view, resolution, representation.value === 'hex', map)) : null;
      if (paths) {
        params.set('pathVersion', paths.version);
        for (const band of paths.missing) params.append('pathBox', band.join(','));
      }
      status.textContent = current ? 'Actualisation des zones…' : 'Chargement de la carte…';
      try {
        if (!shared) params.set('compute','client');
        let response;
        const discardPathPlan = () => {
          paths = null;
          params.delete('pathBox');
          params.delete('pathVersion');
        };
        for (;;) {
          try {
            const compute = params.has('compute');
            response = await (shared ? communityTiles : personalTiles).read((shared ? 'community/' : '') + 'map',
              params, request.signal, key + (!shared && !compute ? '|fallback|' : '|') + resolution,
              shared ? publicCell : undefined, compute ? computeZones : undefined);
          } catch (error) {
            if (request.signal.aborted) throw error;
            if (paths && error.status === 400 && pathBandErrors.has(error.message)) discardPathPlan();
            else if (params.has('compute') && error.localComputation) params.delete('compute');
            else throw error;
            continue;
          }
          if (response?.pathCoverage === undefined) break;
          if (!paths) throw new Error('Couverture des tracés invalide.');
          if (response.pathVersion === paths.version && JSON.stringify(response.pathCoverage) === JSON.stringify(paths.missing)) break;
          discardPathPlan();
        }
        if (!visible() || moving || measureRequest !== request) return;
        measureRequest = null;
        if (!Array.isArray(response?.cells) || (!shared && (response.version !== 1 || !Array.isArray(response.paths)))) {
          throw new Error('Les données cartographiques sont indisponibles.');
        }
        const data = shared ? {cells: response.cells.map(publicCell)} : {...response};
        if (!shared) {
          if (changedScope(data)) return;
          if (revision !== undefined && data.revision !== revision) cache.clear();
          revision = data.revision;
          versionState = !data.indexing ? versionKey(data) : null;
        }
        const entry = {data, resolution, zoom, size, filterKey: key, bounds, checkedExtent};
        if (paths && Array.isArray(data.pathCoverage) && data.pathVersion === paths.version
            && JSON.stringify(data.pathCoverage) === JSON.stringify(paths.missing)) {
          const networkPaths = {data:{paths:data.paths}};
          entry.pathGeometry = combinedPaths([...paths.parts, ...paths.missing.map(band => ({entry:networkPaths, bounds:band}))], map);
          data.paths = [];
        }
        if (!shared && !data.indexing) {
          cache.store(params.toString(), entry);
        }
        if (!shared && !data.indexing && initialFit) {
          initialFit = false;
          if (data.extent) {
            map.fitBounds([[data.extent[1], data.extent[0]], [data.extent[3], data.extent[2]]],
              {padding: [24, 24], maxZoom: 15, animate: false});
            const fitted = privateViewport(map);
            if (resolution !== Math.max(2, Math.min(22, Math.floor(map.getZoom()) + 3))
                || fitted.some((coordinate, index) => coordinate !== view[index])) {
              paint(entry, false);
              queue();
              return;
            }
            clearTimeout(timer);
          }
        }
        paint(entry);
        if (!shared && data.indexing) {
          status.textContent = 'Préparation de la carte…'
            + (data.pendingTrips > 0 ? ' Trajets restants · ' + formatCount.format(data.pendingTrips) : '');
          if (indexingAttempts < 6) timer = setTimeout(requestViewport, Math.min(4000, 1000 * 2 ** indexingAttempts++));
          else status.textContent += ' Actualisez la carte pour vérifier la progression.';
        } else indexingAttempts = 0;
        if (!data.indexing) loadFilters();
      } catch (error) {
        if (visible() && !moving && !request.signal.aborted && (!measureRequest || measureRequest === request)
            && error.name !== 'AbortError') {
          if (shared) {
            communityTiles.clear();
            clearLayers();
          }
          loadError(error, status);
        }
      } finally {
        if (measureRequest === request) measureRequest = null;
      }
    }

    function widenTowardsPrevious(bounds, view, resolution, hex, key) {
      const previous = cache.newest().map(([, entry]) => entry)
        .find(entry => entry.zoom === map.getZoom() && entry.filterKey === key && entry.view
          && entry.data.transportVersion === 1 && entry.data.revision === revision);
      if (!previous) return bounds;
      const [w, s, e, n] = shiftBounds(previous.view, (view[0] + view[2]) / 2);
      const [west, south, east, north] = view;
      if (!overlaps([w, s, e, n], view)) return bounds;
      const zoom = map.getZoom();
      const movement = map.project([south, west], zoom).subtract(map.project([s, w], zoom));
      if (Math.abs(movement.x) < 8 || Math.abs(movement.y) < 8) return bounds;
      const dim = box => {
        const a = map.project([box[1], box[0]], 0), b = map.project([box[3], box[2]], 0);
        return [b.x - a.x, a.y - b.y];
      };
      const [viewWidth, viewHeight] = dim(view);
      const target = budgetResolution(view, resolution, hex, map);
      for (const fraction of [1, .6, .3]) {
        const result = [Math.min(bounds[0], west + (w - west) * fraction),
          Math.min(bounds[1], south + (s - south) * fraction),
          Math.max(bounds[2], east + (e - east) * fraction),
          Math.max(bounds[3], north + (n - north) * fraction)];
        const [width, height] = dim(result);
        if (width <= 256 && width * height <= 1.8 * viewWidth * viewHeight
            && budgetResolution(result, resolution, hex, map) === target) return result;
      }
      return bounds;
    }

    function pathPlan(bounds, filterKey, zoom, effective) {
      const candidates = cache.newest().flatMap(([key, entry]) =>
        entry.filterKey === filterKey && entry.zoom === zoom && entry.data.revision === revision
          && entry.data.cacheScope === cacheScope && entry.data.resolution === effective && !entry.data.pathsTruncated
          && /^[A-Za-z0-9_-]{43}$/.test(entry.data.pathVersion || '') ? [{key, entry}] : []);
      if (!candidates.length) return null;
      const version = candidates[0].entry.data.pathVersion;
      const compatible = candidates.filter(({entry}) => entry.data.pathVersion === version);
      const proofs = emptyParts(compatible);
      for (const sources of proofs.length ? [[...compatible, ...proofs], compatible] : [compatible]) {
        const covered = coverage(bounds, sources);
        if (covered.limited || !covered.parts.length) continue;
        const missing = mergeAdjacentBounds(covered.missing);
        // A positive geographic width can vanish when projected near a shared edge.
        // Reject the whole candidate rather than treating an unproven sliver as empty.
        if (missing.length > 0 && missing.length <= 4 && missing.every(band => projectablePathBand(band, map))) {
          return {version, parts:covered.parts, missing};
        }
      }
      return null;
    }

    function versionKey(value) {
      return JSON.stringify([value.cacheScope, value.revision, value.pendingTrips || 0, value.indexFailures || 0, Boolean(value.indexing)]);
    }

    function changedScope(value) {
      if (cacheScope !== undefined && value.cacheScope !== cacheScope) {
        cache.clear();
        personalTiles.clear();
        clearLayers();
        onScopeChanged();
        return true;
      }
      cacheScope = value.cacheScope;
      return false;
    }

    async function revalidate() {
      if (!visible() || versionRequest || community()) return;
      if (!versionState) { requestViewport(); return; }
      const previous = versionState;
      const quality = qualityMode();
      const request = new AbortController();
      versionRequest = request;
      cancelMeasure();
      clearLayers();
      status.textContent = 'Vérification de la carte…';
      try {
        const result = await api('map/version' + (quality ? '?quality=1' : ''), {signal: request.signal});
        if (versionRequest !== request || !visible() || community()) return;
        versionRequest = null;
        if (changedScope(result)) return;
        if (previous !== versionKey(result)) { invalidate(); return; }
        requestViewport();
      } catch (error) {
        if (versionRequest !== request || request.signal.aborted || !visible() || community()) return;
        versionRequest = null;
        // A legacy server cannot validate a cached view. Fetch the authoritative view again.
        if (error.status === 404) invalidate();
        else {
          personalTiles.clear();
          cache.clear();
          versionState = null;
          loadError(error, status);
        }
      } finally {
        if (versionRequest === request) versionRequest = null;
      }
    }

    async function computeZones(response, signal, projectFragments) {
      if (response?.compute !== 'client') return response;
      try {
        if (response.inputVersion !== 1) throw new Error('Format de calcul cartographique incompatible.');
        const compute = cells => mapComputation.compute('zone', cells, signal);
        return {...response, cells:await (projectFragments ? projectFragments(compute) : compute(response.cells))};
      } catch (error) {
        if (error.name !== 'AbortError') error.localComputation = true;
        throw error;
      }
    }

    function queue() {
      selector.disabled = true;
      clearTimeout(timer);
      timer = setTimeout(requestViewport, idleDelay);
    }

    function onMoveStart() {
      if (!visible()) return;
      initialFit = false;
      moving = true;
      selector.disabled = true;
      cancelMeasure();
      clearSelection();
      if (current && !community()) {
        status.textContent = 'Mesures en mémoire';
        status.dataset.preview = 'true';
      } else if (current) status.textContent = 'Aperçu des dernières zones chargées.';
      schedulePreview();
    }

    function onMoveEnd() {
      if (!visible()) return;
      moving = false;
      schedulePreview();
      queue();
    }

    function schedulePreview() {
      if (!visible() || community() || versionRequest || previewFrame) return;
      previewFrame = requestAnimationFrame(updatePreview);
    }

    function updatePreview() {
      previewFrame = 0;
      if (!visible() || community() || versionRequest) return;
      renderer?.ensureViewport();
      const params = filters();
      if (!params) return;
      if (wantsPaths()) params.set('paths', '1');
      const key = params.toString();
      const zoom = map.getZoom();
      const resolution = Math.max(2, Math.min(22, Math.floor(zoom) + 3));
      const view = privateViewport(map);
      const hex = representation.value === 'hex';
      const effective = budgetResolution(view, resolution, hex, map);
      if (current?.filterKey === key && current.zoom === zoom && current.data.resolution === effective
          && current.bounds[0] <= view[0] && current.bounds[1] <= view[1]
          && current.bounds[2] >= view[2] && current.bounds[3] >= view[3]) return;
      const area = privateViewport(map, 96);
      const candidates = cache.newest().flatMap(([keyOfEntry, entry]) =>
        entry.filterKey === key && entry.zoom === zoom && entry.resolution === resolution
          && entry.data.revision === revision && entry.data.cacheScope === cacheScope
          && entry.data.transportVersion === 1 && entry.data.resolution === effective ? [{key:keyOfEntry, entry}] : []);
      const cover = coveredParts(area, candidates);
      if (!cover?.parts.length) {
        if (current) {
          clearLayers();
          status.textContent = '';
        }
        return;
      }
      const preview = assembleCached(area, area, resolution, key, cover.parts, false);
      paint(preview, false);
    }

    function paint(entry, stable = true) {
      const reference = map.getCenter().lng;
      const world = Math.floor((reference + 180) / 360);
      if (current !== entry || drawnWorld !== world) {
        const reuse = !community() && current?.filterKey === entry.filterKey && drawnWorld === world
          && current.data.revision === entry.data.revision && current.data.cacheScope === entry.data.cacheScope
          && current.data.resolution === entry.data.resolution;
        if (!reuse) clearLayers();
        current = entry;
        drawnWorld = world;
        if (!renderer) renderer = routeLayers.canvasRenderer({pane: 'personalZones', padding: .3, followViewport:community()});
        if (!shapes) shapes = L.layerGroup().addTo(map);
        const theme = getComputedStyle(map.getContainer());
        heatSamples = buildHeat(entry.data.cells, theme);
        const remaining = new Set(zones.keys());
        for (const cell of representation.value === 'traces' ? [] : entry.data.cells) {
          remaining.delete(cell.id);
          const existing = zones.get(cell.id);
          if (existing) {
            if (existing.cell !== cell || representation.value === 'heat') existing.shape.setStyle(zoneStyle(cell, false, theme));
            existing.cell = cell;
            existing.shape.getTooltip().getContent().textContent = cellSummary(cell);
            continue;
          }
          const shape = routeLayers.cellShape(cell, reference, {
            ...zoneStyle(cell, false, theme), pane: 'personalZones', renderer, bubblingMouseEvents: false,
          });
          if (!shape) continue;
          shape.addTo(shapes);
          shape.on('click', () => {
            selectCell(cell.id);
          });
          const caption = document.createElement('span');
          caption.textContent = cellSummary(cell);
          shape.bindTooltip(caption, {sticky: true, direction: 'top', className: 'zone-tooltip'});
          zones.set(cell.id, {cell, shape});
        }
        for (const id of remaining) {
          shapes.removeLayer(zones.get(id).shape);
          zones.delete(id);
        }
        if (wantsPaths()) {
          const paths = entry.pathGeometry || geometry(entry.data.paths, reference);
          if (detachRoutes) detachRoutes.update(paths);
          else if (paths.segments.some(lines => lines.length)) detachRoutes = routeLayers.draw(map, paths, true);
        }
        if (!community()) renderer.flush();
      }
      if (!stable) {
        selector.disabled = true;
        status.textContent = 'Mesures en mémoire';
        status.dataset.preview = 'true';
        return;
      }
      delete status.dataset.preview;
      const view = viewport(map);
      const inView = Array.from(zones.values(), zone => zone.cell)
        .filter(cell => routeLayers.cellVisible(cell, view));
      const visibleSelection = selected;
      selector.replaceChildren(new Option('Sélectionner une zone', ''), ...inView.map((cell, index) =>
        new Option('Zone ' + (index + 1) + ' · ' + cellSummary(cell), cell.id)));
      if (visibleSelection) selector.value = visibleSelection;
      selector.disabled = !stable || Boolean(entry.data.indexing) || !inView.length;
      if (stable) entry.view = community() ? view : privateViewport(map);
      zonePanel.hidden = !inView.length;
      if (representation.value === 'traces' && stable) {
        status.textContent = entry.data.paths.length || entry.pathGeometry?.segments.some(lines => lines.length)
          ? 'Tracés personnels' + (entry.data.pathsTruncated ? ' · Tracés partiellement affichés' : '') : 'Aucun tracé dans cette vue.';
      } else if (!inView.length) {
        status.textContent = community() ? 'Aucune zone publiée dans cette vue pour ces filtres.'
          : !entry.data.extent && (entry.checkedExtent || entry.data.transportVersion === undefined)
          ? 'Aucune mesure géolocalisée pour ces filtres.' : 'Aucune zone mesurée dans cette vue.';
      } else {
        const [west, south, east, north] = inView[0].bounds;
        const middle = (south + north) / 2;
        const width = map.distance([middle, west], [middle, east]);
        const distance = width >= 1000 ? formatCount.format(Math.round(width / 1000)) + ' km'
          : formatCount.format(Math.round(width)) + ' m';
        status.textContent = formatCount.format(inView.length) + (inView.length === 1 ? ' zone visible' : ' zones visibles')
          + ' · Maille d’environ ' + distance + (!community() && entry.data.pathsTruncated ? ' · Tracés partiellement affichés' : '')
          + (community() && inView.some(cell => cell.historical) ? ' · Certaines zones affichent des données historiques' : '');
      }
    }

    function buildHeat(cells, theme) {
      const samples = new Map();
      if (representation.value !== 'heat') return samples;
      for (const cell of cells) {
        const rate = qualityMode() ? cell.quality?.score / 100 : pickedRate(cell);
        if (!Number.isFinite(rate)) continue;
        const color = qualityMode() ? qualityPalette[scoreBand(cell.quality.score)] : paletteNames[category(rate)];
        samples.set(cell.id, [theme.getPropertyValue(color).trim(), .24 + .7 * Math.sqrt(rate)]);
      }
      return samples;
    }

    function zoneStyle(cell, focused = false, theme = getComputedStyle(map.getContainer())) {
      const quality = qualityMode() && (community() || cell.observedMs > 0) ? cell.quality : null;
      const name = qualityMode() ? qualityPalette[scoreBand(quality?.score)]
        : paletteNames[category(pickedRate(cell))];
      const fill = theme.getPropertyValue(name).trim();
      const dark = document.documentElement.dataset.theme === 'dark';
      const style = focused
        ? {weight: dark ? 3.2 : 3, opacity: 1, fillOpacity: dark ? .74 : .65}
        : {weight: dark ? 1.25 : 1, opacity: dark ? .9 : .8, fillOpacity: dark ? .58 : .41};
      const dashes = [];
      if ((community() && cell.historical) || quality?.estimated) dashes.push(5, 4);
      if ((community() && cell.lowReliability) || quality?.partial) dashes.push(2, 3);
      const missing = qualityMode() ? !Number.isFinite(quality?.score) : !Number.isFinite(pickedRate(cell));
      const heat = representation.value === 'heat' && !missing && routeLayers.heatTile(cell.id, heatSamples);
      return {...style, ...(heat && !focused && !dashes.length ? {weight:0} : {}), heat,
        ...routeLayers.missingStyle(missing ? missingStyle : 'gray', focused), color: focused ? theme.getPropertyValue('--zone-ring').trim() : fill, fillColor: fill,
        dashArray: dashes.length ? dashes.join(' ') : null};
    }

    function recolor() {
      const theme = getComputedStyle(map.getContainer());
      heatSamples = buildHeat(current?.data.cells || [], theme);
      for (const [id, zone] of zones) zone.shape.setStyle(zoneStyle(zone.cell, selected === id, theme));
    }

    function renderQuality(quality, observedMs, show) {
      const shared = community();
      element('zone-quality').hidden = !show;
      element('zone-quality-title').textContent = shared ? 'Qualité communautaire' : 'Qualité absolue';
      element('zone-quality-components').hidden = !show || shared;
      const data = show && (shared || observedMs > 0) ? quality : null;
      const detail = shared ? null : data;
      const component = value => Number.isFinite(value) ? scoreText(value) : '—';
      element('zone-quality-score').textContent = show ? scoreText(data?.score) : '';
      const labels = [];
      if (show) {
        if (!Number.isFinite(data?.score)) labels.push(shared ? 'Aucune note publiable pour cette zone.' : 'Aucune note disponible pour cette zone.');
        if (!shared && data?.score === 0 && data.availability === 0) labels.push('Coupure pendant toute la durée observée.');
        if (data?.partial) labels.push(data.availabilityOnly ? 'Note partielle, disponibilité seule.'
          : shared ? 'Note partielle.' : 'Note partielle, composantes manquantes.');
        if (data?.estimated) labels.push('La note utilise un débit estimé qui peut différer fortement de la situation sur place.');
      }
      element('zone-quality-status').textContent = labels.join(' ');
      element('zone-quality-availability').textContent = Number.isFinite(detail?.availability) ? rateText(detail.availability) : '—';
      element('zone-quality-throughput').textContent = component(detail?.throughputScore);
      element('zone-quality-latency').textContent = component(detail?.latencyScore);
      element('zone-quality-stability').textContent = component(detail?.stabilityScore);
      const speeds = [];
      if (Number.isFinite(detail?.downloadMbps)) {
        speeds.push('Réception ' + formatMeasurement.format(detail.downloadMbps) + ' Mbit/s'
          + (detail.estimatedDownload === true ? ' (estimée)' : ''));
      }
      if (Number.isFinite(detail?.uploadMbps)) {
        speeds.push('Envoi ' + formatMeasurement.format(detail.uploadMbps) + ' Mbit/s'
          + (detail.estimatedUpload === true ? ' (estimé)' : ''));
      }
      element('zone-quality-speed').textContent = speeds.join(' · ');
      element('zone-quality-latency-ms').textContent = Number.isFinite(detail?.idleLatencyMs)
        ? formatMeasurement.format(detail.idleLatencyMs) + ' ms' : '';
      element('zone-quality-outages').textContent = Number.isFinite(detail?.outageCount)
        ? formatCount.format(detail.outageCount) + (detail.outageCount === 1 ? ' coupure' : ' coupures') : '';
    }

    async function selectCell(id) {
      if (!visible() || selector.disabled || moving || measureRequest || current?.data.indexing) return;
      clearSelection();
      const zone = zones.get(id);
      if (!zone) return;
      selected = id;
      selector.value = id;
      zone.shape.setStyle(zoneStyle(zone.cell, true)).bringToFront();
      const area = zone.shape.getBounds();
      const view = map.getBounds();
      zone.shape.openTooltip([
        (Math.max(area.getSouth(), view.getSouth()) + Math.min(area.getNorth(), view.getNorth())) / 2,
        (Math.max(area.getWest(), view.getWest()) + Math.min(area.getEast(), view.getEast())) / 2,
      ]);
      details.hidden = false;
      element('zone-rate').textContent = rateText(zone.cell.rate);
      element('zone-mean-rate').textContent = rateText(zone.cell.meanTripRate);
      element('zone-observed').textContent = formatDuration(zone.cell.observedMs);
      element('zone-outage').textContent = formatDuration(zone.cell.outageMs);
      element('zone-recurrence').textContent = recurrence(zone.cell);
      if (qualityMode()) renderQuality(zone.cell.quality, zone.cell.observedMs, true);
      if (community()) {
        element('zone-accounts').textContent = formatCount.format(zone.cell.accounts);
        const {windowStartMs, windowEndMs, historical} = zone.cell;
        const historicalPeriod = historical && Number.isFinite(windowStartMs) && Number.isFinite(windowEndMs) && windowEndMs > windowStartMs
          ? ' Du ' + periodDay.format(windowStartMs) + ' au ' + periodDay.format(windowEndMs - 1) + ' (UTC).' : '';
        zoneStatus.textContent = [
          historical ? 'Données historiques.' + historicalPeriod : '',
          zone.cell.lowReliability ? 'Données insuffisantes. Le volume d’observations est trop faible pour tirer une conclusion fiable.' : '',
        ].filter(Boolean).join(' ');
        return;
      }
      if (zone.cell.chart) {
        renderDevicesDetail(zone.cell.byDevice);
        renderPersonalChart(zone.cell.chart);
        return;
      }
      zoneStatus.textContent = 'Chargement du détail par appareil…';
      const params = filters();
      params.set('cell', id);
      const request = new AbortController();
      cellRequest = request;
      try {
        const result = await api('map/cell?' + params, {signal: request.signal});
        if (!visible() || cellRequest !== request || selected !== id) return;
        if (result.revision !== revision) {
          invalidate();
          return;
        }
        if (qualityMode()) renderQuality(result.cell?.quality, result.cell?.observedMs, true);
        renderDevicesDetail(result.devices);
      } catch (error) {
        if (cellRequest === request && error.name !== 'AbortError') onError(error, zoneStatus);
      } finally {
        if (cellRequest === request) cellRequest = null;
      }
    }

    function renderPersonalChart(chart) {
      const panel = document.createElement('details');
      panel.className = 'score-method';
      const title = document.createElement('summary');
      title.textContent = 'Temps hors ligne par trajet';
      const description = document.createElement('p');
      description.textContent = chart.incidentCount === null ? 'Nombre de coupures indisponible.'
        : formatCount.format(chart.incidentCount) + (chart.incidentCount === 1 ? ' coupure dans la zone.' : ' coupures dans la zone.');
      const times = chart.incidentDurations;
      if (times.length) {
        const mid = Math.floor(times.length / 2);
        const median = times.length % 2 ? times[mid] : (times[mid - 1] + times[mid]) / 2;
        description.textContent += ' Durée médiane : ' + formatDuration(median)
          + ' · 95e percentile : ' + formatDuration(times[Math.ceil(times.length * .95) - 1]) + '.';
      }
      const passageNote = document.createElement('p');
      passageNote.className = 'muted';
      passageNote.textContent = 'Premier passage observé dans la zone, en heure locale.';
      const rows = document.createElement('ol');
      const navigation = document.createElement('div');
      navigation.className = 'zone-chart-navigation';
      const range = document.createElement('p');
      range.setAttribute('role', 'status');
      const pageSize = 12;
      let offset = 0;
      const previous = pageButton('Précédent', -1, 'Page précédente des trajets');
      const next = pageButton('Suivant', 1, 'Page suivante des trajets');
      navigation.append(previous, range, next);

      function pageButton(label, direction, description) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'secondary';
        button.textContent = label;
        button.setAttribute('aria-label', description);
        button.addEventListener('click', () => {
          const destination = offset + pageSize * direction;
          if (destination < 0 || destination >= chart.trips.length) return;
          offset = destination;
          renderPage();
        });
        return button;
      }

      function renderPage() {
        const page = chart.trips.slice(offset, offset + pageSize);
        rows.start = offset + 1;
        rows.replaceChildren(...page.map(trip => {
          const row = document.createElement('li');
          const info = document.createElement('div');
          const when = Number.isFinite(trip.passageMs) ? new Date(trip.passageMs) : null;
          if (when && Number.isFinite(when.getTime())) {
            const date = document.createElement('time');
            date.dateTime = when.toISOString();
            date.textContent = passageDate.format(when);
            info.append(date);
          } else info.append('Heure de passage indisponible');
          if (trip.deviceLabel) info.append(' · ' + trip.deviceLabel);
          const duration = document.createElement('span');
          duration.textContent = formatDuration(trip.outageMs) + ' hors ligne sur ' + formatDuration(trip.observedMs);
          const bar = document.createElement('progress');
          bar.max = trip.observedMs;
          bar.value = trip.outageMs;
          bar.setAttribute('aria-label', duration.textContent);
          row.append(info, duration, bar);
          return row;
        }));
        range.textContent = page.length
          ? 'Trajets ' + formatCount.format(offset + 1) + ' à ' + formatCount.format(offset + page.length)
            + ' sur ' + formatCount.format(chart.totalTrips)
          : 'Aucun trajet observé';
        previous.setAttribute('aria-disabled', String(offset === 0));
        next.setAttribute('aria-disabled', String(offset + page.length >= chart.trips.length));
      }
      renderPage();
      previous.hidden = next.hidden = chart.trips.length <= pageSize;
      panel.append(title, description, passageNote, navigation, rows);
      element('zone-personal-chart').replaceChildren(panel);
    }

    function renderDevicesDetail(devices) {
        for (const item of devices) {
          const row = document.createElement('li');
          const label = document.createElement('strong');
          label.textContent = item.label;
          const detail = document.createElement('span');
          detail.textContent = 'Temps hors ligne ' + rateText(item.rate) + ' · Moyenne par trajet ' + rateText(item.meanTripRate) + ' · ' + formatDuration(item.observedMs)
            + ' observées · trajets touchés ' + recurrence(item);
          if (qualityMode() && item.quality) {
            detail.textContent += ' · Qualité ' + scoreText(item.quality.score)
              + (item.quality.partial ? ' (note partielle)' : '') + (item.quality.estimated ? ' (estimée)' : '');
          }
          row.append(label, detail);
          deviceList.append(row);
        }
        zoneStatus.textContent = devices.length ? '' : 'Aucun appareil identifié dans cette zone.';
    }

    function suspendRequests() {
      moving = false;
      cancelAnimationFrame(previewFrame);
      previewFrame = 0;
      versionRequest?.abort();
      versionRequest = null;
      cancelMeasure();
      cancelCell();
      filterRequest?.abort();
      filterRequest = null;
    }

    function setVisible(next) {
      if (shown === next) return;
      shown = next;
      showIndicator();
      if (!visible()) {
        deviceField.open = false;
        suspendRequests();
        clearLayers();
      } else {
        element('trip-caption').textContent = caption();
        loadFilters();
        if (community()) requestViewport();
        else revalidate();
      }
    }

    function leaveDetail() {
      if (active) return;
      if (viewBeforeDetail) {
        map.setView(viewBeforeDetail.center, viewBeforeDetail.zoom, {animate: false});
        viewBeforeDetail = null;
      }
      active = true;
      showIndicator();
      element('trip-caption').textContent = caption();
      if (visible()) {
        loadFilters();
        if (community()) requestViewport();
        else revalidate();
      }
    }

    function enterDetail() {
      if (!active) return;
      viewBeforeDetail = {center: map.getCenter(), zoom: map.getZoom()};
      active = false;
      showIndicator();
      suspendRequests();
      clearLayers();
    }

    function invalidate() {
      personalTiles.clear();
      communityTiles.clear();
      indexingAttempts = 0;
      cache.clear();
      revision = undefined;
      versionState = null;
      catalogue = null;
      personalCatalogue = null;
      suspendRequests();
      mapComputation.clear();
      clearLayers();
      if (visible()) {
        loadFilters();
        requestViewport();
      }
    }

    function setMode(next) {
      if (mode === next) return;
      const fields = [operator, period, from, to, indicator];
      if (!community()) {
        savedPersonal = fields.map(input => input.value);
        personalCatalogue = catalogue;
      }
      suspendRequests();
      communityTiles.clear();
      clearLayers();
      mode = next;
      communityPaused = false;
      pendingOperator = '';
      initialFit = false;
      const shared = community();
      const traces = representation.querySelector('option[value="traces"]');
      if (shared && representation.value === 'traces') {
        restoreTraces = true;
        representation.value = 'square';
      } else if (!shared && restoreTraces) {
        restoreTraces = false;
        representation.value = 'traces';
      }
      traces.disabled = traces.hidden = shared;
      shownRepresentation = representation.value;
      catalogue = shared ? null : personalCatalogue;
      if (!shared && catalogue) renderDevices(catalogue.devices);
      setOptions(operator, catalogue?.operators || [], 'Tous');
      for (const [i, field] of fields.entries()) field.value = shared ? '' : savedPersonal?.[i] || '';
      element('map-device-field').hidden = shared;
      if (!indicator.value) indicator.value = 'outage';
      filterForm.classList.toggle('community-filters', shared);
      element('map-date-range').hidden = period.value !== 'custom';
      element('personal-route-legend').hidden = shared;
      element('community-history-legend').hidden = !shared;
      element('community-confidence-legend').hidden = !shared;
      element('zone-community-accounts').hidden = !shared;
      period.options[0].textContent = shared ? '90 j ou avant' : 'Historique';
      element('trip-caption').textContent = caption();
      feedbackReset();
      showIndicator();
      if (visible()) {
        loadFilters();
        if (shared) requestViewport();
        else revalidate();
      }
    }

    function feedbackReset() {
      filterStatus.textContent = '';
      filterStatus.hidden = true;
      status.textContent = '';
    }

    function pauseCommunity(paused) {
      if (!community() || paused === communityPaused) return;
      communityPaused = paused;
      showIndicator();
      suspendRequests();
      clearLayers();
      catalogue = null;
      if (paused) {
        communityTiles.clear();
        pendingOperator = operator.value || pendingOperator;
        setOptions(operator, [], 'Tous');
        status.textContent = '';
      } else if (visible()) {
        loadFilters();
        requestViewport();
      }
    }

    const changeZone = () => selectCell(selector.value);
    const submit = event => event.preventDefault();
    function closeDevicesOnEscape(event) {
      if (event.key !== 'Escape' || !deviceField.open) return;
      event.preventDefault();
      deviceField.open = false;
      deviceField.querySelector('summary').focus();
    }
    function closeDevicesOutside(event) {
      if (deviceField.open && !deviceField.contains(event.target)) deviceField.open = false;
    }
    filterForm.addEventListener('change', changeFilters);
    filterForm.addEventListener('submit', submit);
    filterForm.addEventListener('keydown', closeDevicesOnEscape);
    document.addEventListener('pointerdown', closeDevicesOutside);
    selector.addEventListener('change', changeZone);
    window.addEventListener('networkmapper-themechange', recolor);
    map.on('movestart zoomstart', onMoveStart);
    map.on('moveend zoomend resize', onMoveEnd);
    map.on('move', schedulePreview);

    function dispose() {
      personalTiles.clear();
      communityTiles.clear();
      destroyed = true;
      showIndicator();
      suspendRequests();
      mapComputation.clear();
      clearLayers();
      cache.clear();
      filterForm.reset();
      element('map-indicator-field').hidden = false;
      element('map-device-field').hidden = false;
      filterForm.classList.remove('community-filters');
      element('personal-route-legend').hidden = false;
      element('community-history-legend').hidden = true;
      element('community-confidence-legend').hidden = true;
      element('zone-community-accounts').hidden = true;
      period.options[0].textContent = 'Historique';
      selectedDevices.clear();
      showPaths.checked = true;
      const traces = representation.querySelector('option[value="traces"]');
      traces.hidden = traces.disabled = false;
      representation.value = 'square';
      renderDevices([]);
      element('map-device-field').open = false;
      element('map-device-message').textContent = '';
      setOptions(operator, [], 'Tous');
      element('map-date-range').hidden = true;
      filterStatus.hidden = true;
      filterForm.removeEventListener('change', changeFilters);
      device.removeEventListener('change', chooseDevices);
      filterForm.removeEventListener('submit', submit);
      filterForm.removeEventListener('keydown', closeDevicesOnEscape);
      document.removeEventListener('pointerdown', closeDevicesOutside);
      selector.removeEventListener('change', changeZone);
      window.removeEventListener('networkmapper-themechange', recolor);
      map.off('movestart zoomstart', onMoveStart);
      map.off('moveend zoomend resize', onMoveEnd);
      map.off('move', schedulePreview);
    }

    return {setVisible, enterDetail, leaveDetail, invalidate, setMode, pauseCommunity, revalidate, dispose,
      preferences(value, initial) {
        missingStyle = value.missingStyle;
        if (initial && !indicatorTouched) {
          const preferred = {cumulative:'outage', meanTripRate:'mean', quality:'quality'}[value.indicator];
          if (community()) savedPersonal[4] = preferred;
          else if (indicator.value !== preferred) {
            indicator.value = preferred;
            if (visible()) changeFilters();
          }
        }
        recolor();
      }};
  }

  return {create, viewport, shiftBounds, overlaps};
})();
