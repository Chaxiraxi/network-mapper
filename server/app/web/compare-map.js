'use strict';

const comparisonMaps = (() => {
  const dayMs = 86_400_000;
  const settleMs = 180;
  const number = new Intl.NumberFormat('fr-CH', {maximumFractionDigits: 2});
  const percent = new Intl.NumberFormat('fr-CH', {style: 'percent', maximumFractionDigits: 1});

  function signed(value, unit) {
    if (!Number.isFinite(value)) return 'Indisponible';
    if (!value) return '0 ' + unit;
    const magnitude = Math.abs(value);
    return (value > 0 ? '+' : '−') + (magnitude < .01 ? ' < 0,01' : number.format(magnitude)) + ' ' + unit;
  }

  function comparisonCell({id, bounds, ...metrics}, shared) {
    return {id, bounds, metrics: compareMetrics(metrics, shared)};
  }

  function difference(metrics) {
    return metrics.comparableMs > 0 ? metrics.excessPoints : null;
  }

  function compareMetrics(source, shared) {
    const {observedMs, outageMs, comparableMs, comparableOutageMs, expectedOutageMs, excessOutageMs,
      excessPoints, excessMinutesPerHour, coverage, lowReliability, nonComparableMs,
      unknownOperatorMs, outageOnNonComparableMs, sameModel, otherModels, otherOperators} = source;
    const relative = source.performancePercentile;
    const performancePercentile = shared && comparableMs > 0 && Number.isFinite(relative) && relative >= 0 && relative <= 100
      ? relative : null;
    return {observedMs, outageMs, comparableMs, comparableOutageMs, expectedOutageMs, excessOutageMs,
      excessPoints, excessMinutesPerHour, coverage, lowReliability, nonComparableMs, unknownOperatorMs,
      outageOnNonComparableMs, sameModel, otherModels, otherOperators, performancePercentile};
  }

  function create({map, api, onError, onDenied, formatDuration}) {
    const element = id => document.getElementById(id);
    const settings = element('compare-filters');
    const device = element('compare-device');
    const reference = element('compare-reference');
    const otherDevice = element('compare-reference-device');
    const operator = element('compare-operator');
    const from = element('compare-from');
    const to = element('compare-to');
    const feedback = element('compare-filter-status');
    const status = element('map-status');
    const selector = element('compare-zone-select');
    const pane = map.getPane('comparisonZones') || map.createPane('comparisonZones');
    pane.style.zIndex = '340';
    const bindings = new AbortController();
    const zones = new Map();
    let active = false, shown = false, moved = false, allowed = false, paused = false;
    let catalogue, facetRequest, mapRequest, timer, layer, renderer, currentKey, currentSummary, selected;
    let threshold;
    let diagnosis;

    function isCommunity() { return reference.value === 'community'; }
    function visible() { return active && shown && !(isCommunity() && paused); }

    function setOptions(select, options, fallback, value = select.value) {
      select.replaceChildren(new Option(fallback, ''), ...options.map(({id, label}) => new Option(label, id)));
      if (options.some(option => option.id === value)) select.value = value;
    }

    function distinguishDevices(devices) {
      const counts = new Map();
      for (const item of devices) counts.set(item.label, (counts.get(item.label) || 0) + 1);
      return devices.map(item => ({id: item.id,
        label: counts.get(item.label) > 1 ? item.label + ' · ' + item.id.slice(0, 8) : item.label}));
    }

    function canUseCommunity() { return allowed && Boolean(catalogue?.communityAccess); }

    function restoreReference(defaultChoice = false) {
      const devices = catalogue?.devices || [];
      const community = canUseCommunity();
      const previous = reference.value;
      reference.replaceChildren(new Option('Autre appareil personnel', 'personal'));
      if (community) reference.add(new Option('Communauté', 'community'));
      const others = devices.filter(option => option.id !== device.value);
      const previousDevice = otherDevice.value;
      setOptions(otherDevice, others, 'Sans référence personnelle');
      if (!otherDevice.value && others.length && (defaultChoice || previousDevice)) otherDevice.value = others[0].id;
      if (community && (previous === 'community' || (defaultChoice && others.length === 0))) {
        reference.value = 'community';
      }
      element('compare-reference-device-field').hidden = isCommunity();
    }

    async function fetchCatalogue() {
      if (!visible() || catalogue || facetRequest) return;
      feedback.textContent = 'Chargement des appareils et opérateurs…';
      const request = new AbortController();
      facetRequest = request;
      try {
        const response = await api('compare/filters', {signal: request.signal});
        if (facetRequest !== request || !visible()) return;
        if (!Array.isArray(response?.devices) || !Array.isArray(response.operators)) throw invalid();
        catalogue = {...response, devices: distinguishDevices(response.devices)};
        setOptions(device, catalogue.devices, 'Choisir un téléphone', device.value || catalogue.devices[0]?.id);
        if (!device.value && catalogue.devices.length) device.value = catalogue.devices[0].id;
        setOptions(operator, catalogue.operators, 'Tous les opérateurs');
        restoreReference(true);
        fetchViewport();
      } catch (error) {
        if (facetRequest === request && !request.signal.aborted) onError(error, feedback);
      } finally {
        if (facetRequest === request) facetRequest = null;
      }
    }

    function resetPeriod() {
      const today = new Date();
      today.setUTCHours(0, 0, 0, 0);
      to.value = today.toISOString().slice(0, 10);
      from.value = new Date(today.getTime() - 89 * dayMs).toISOString().slice(0, 10);
    }

    function query() {
      if (!device.value) {
        feedback.textContent = 'Aucun téléphone identifié pour cette comparaison.';
        return null;
      }
      const start = from.valueAsNumber;
      const end = to.valueAsNumber + dayMs;
      if (!Number.isFinite(start) || !Number.isFinite(end) || start < 0 || end <= start) {
        feedback.textContent = 'Choisissez une période valide avec les mêmes dates pour les deux appareils.';
        return null;
      }
      feedback.textContent = isCommunity() ? 'Référence communautaire indépendante, sans les mesures de votre compte.' : '';
      const bounds = personalMaps.viewport(map);
      const params = new URLSearchParams({
        deviceId: device.value, mode: reference.value,
        resolution: Math.max(2, Math.min(22, Math.floor(map.getZoom()) + 3)),
        bbox: bounds.map(value => value.toFixed(7)).join(','), fromMs: start, toMs: end,
      });
      if (!isCommunity() && otherDevice.value && otherDevice.value !== device.value) {
        params.set('referenceDeviceId', otherDevice.value);
      }
      if (operator.value) params.set('operator', operator.value);
      return params;
    }

    function cancelMap() {
      clearTimeout(timer);
      mapRequest?.abort();
      mapRequest = null;
    }

    function clearSelection() {
      if (selected) {
        selected.shape.closeTooltip();
        selected.shape.setStyle(zoneStyle(selected.cell));
      }
      selected = null;
      selector.value = '';
      element('compare-zone-detail').hidden = true;
      element('compare-zone-metrics').replaceChildren();
      element('compare-zone-note').textContent = '';
      element('compare-zone-context').replaceChildren();
    }

    function clearMap() {
      clearSelection();
      layer?.remove();
      renderer?.remove();
      layer = null;
      renderer = null;
      zones.clear();
      selector.replaceChildren(new Option('Sélectionner une zone', ''));
      element('compare-zones').hidden = true;
      element('compare-summary').hidden = true;
      element('compare-performance-method').hidden = true;
      element('compare-summary-metrics').replaceChildren();
      element('compare-summary-note').textContent = '';
      currentKey = null;
      currentSummary = null;
      diagnosis = null;
      clearDiagnosis();
      threshold = undefined;
    }

    function invalid() { return new Error('Les données de comparaison sont indisponibles.'); }

    async function fetchViewport() {
      if (!visible() || moved || !catalogue) return;
      const params = query();
      if (!params) {
        status.textContent = '';
        return;
      }
      const key = params.toString();
      if (!isCommunity() && key === currentKey && currentSummary) {
        renderSummary(currentSummary);
        renderDiagnosis();
        return;
      }
      cancelMap();
      clearSelection();
      const request = new AbortController();
      mapRequest = request;
      const shared = isCommunity();
      status.textContent = zones.size ? 'Actualisation de la comparaison…' : 'Chargement de la comparaison…';
      try {
        const response = await api('compare/map?' + params, {signal: request.signal});
        if (mapRequest !== request || !visible() || moved) return;
        if (!response?.summary || !Array.isArray(response.cells)) throw invalid();
        const cells = response.cells.map(cell => comparisonCell(cell, shared));
        clearMap();
        threshold = response.threshold;
        currentKey = key;
        currentSummary = compareMetrics(response.summary, shared);
        diagnosis = response.diagnostic;
        draw(cells);
        renderSummary(currentSummary);
        renderDiagnosis();
      } catch (error) {
        if (mapRequest !== request || request.signal.aborted) return;
        clearMap();
        if (shared && error.status === 403) onDenied();
        else onError(error, status);
      } finally {
        if (mapRequest === request) mapRequest = null;
      }
    }

    function queue() {
      clearTimeout(timer);
      timer = setTimeout(fetchViewport, settleMs);
    }

    function change(event) {
      if (event.target === device) restoreReference();
      element('compare-reference-device-field').hidden = isCommunity();
      cancelMap();
      clearMap();
      status.textContent = '';
      if (visible()) queue();
    }

    function startMove() {
      if (!visible()) return;
      moved = true;
      cancelMap();
      clearSelection();
      element('compare-summary').hidden = true;
      clearDiagnosis();
      if (zones.size) status.textContent = 'Aperçu de la dernière comparaison chargée.';
    }

    function endMove() {
      if (!visible()) return;
      moved = false;
      queue();
    }

    function valueSummary(metrics) {
      const points = difference(metrics);
      if (!Number.isFinite(points)) return 'Comparaison indisponible';
      return signed(points, 'points') + (metrics.lowReliability ? ' · Données insuffisantes' : '');
    }

    function zoneStyle(cell, focused = false, palette = getComputedStyle(map.getContainer())) {
      const points = difference(cell.metrics);
      const {lowReliability} = cell.metrics;
      const unmeasured = !Number.isFinite(points);
      let color = '--compare-missing';
      if (!unmeasured) color = points === 0 ? '--compare-even' : points < 0 ? '--compare-less' : '--compare-more';
      const fill = palette.getPropertyValue(color).trim();
      const strength = unmeasured ? 0 : Math.min(1, Math.abs(points) / 20);
      return {color: focused ? palette.getPropertyValue('--zone-ring').trim() : fill, fillColor: fill,
        opacity: focused ? 1 : .9, weight: focused ? 3 : 1.3, fillOpacity: unmeasured ? .06 : .37 + strength * .25,
        dashArray: unmeasured ? '6 4' : lowReliability ? '2 3' : null};
    }

    function draw(cells) {
      const view = personalMaps.viewport(map);
      const center = (view[0] + view[2]) / 2;
      const lng = map.getCenter().lng;
      const palette = getComputedStyle(map.getContainer());
      layer = L.layerGroup().addTo(map);
      renderer = L.canvas({pane: 'comparisonZones', padding: .15});
      const options = [new Option('Sélectionner une zone', '')];
      for (const cell of cells) {
        if (!personalMaps.overlaps(personalMaps.shiftBounds(cell.bounds, center), view)) continue;
        const [west, south, east, north] = personalMaps.shiftBounds(cell.bounds, lng);
        const shape = L.rectangle([[south, west], [north, east]], {
          ...zoneStyle(cell, false, palette), renderer, pane: 'comparisonZones', bubblingMouseEvents: false,
        }).addTo(layer);
        const label = document.createElement('span');
        label.textContent = valueSummary(cell.metrics);
        shape.bindTooltip(label);
        shape.on('click', () => pick(cell.id));
        zones.set(cell.id, {cell, shape});
        options.push(new Option('Zone ' + zones.size + ' · ' + label.textContent, cell.id));
      }
      selector.replaceChildren(...options);
      element('compare-zones').hidden = !zones.size;
    }

    function metric(parent, label, value, id) {
      const group = document.createElement('div');
      const title = document.createElement('dt');
      const result = document.createElement('dd');
      title.textContent = label;
      result.textContent = value;
      if (id) result.id = id;
      group.append(title, result);
      parent.append(group);
    }

    function metricBlock(container, values, context) {
      container.replaceChildren();
      const comparable = values.comparableMs > 0;
      const duration = value => Number.isFinite(value) ? formatDuration(value) : '—';
      metric(container, 'Écart de temps hors ligne', signed(difference(values), 'points'));
      metric(container, 'Écart par heure comparable', signed(comparable ? values.excessMinutesPerHour : null, 'min/h'));
      metric(container, 'Temps coupé réel / attendu', comparable
        ? duration(values.comparableOutageMs) + ' / ' + duration(values.expectedOutageMs) : '—');
      const excess = values.excessOutageMs;
      metric(container, 'Différence de temps coupé', comparable && Number.isFinite(excess)
        ? (excess > 0 ? '+ ' : excess < 0 ? '− ' : '') + duration(Math.abs(excess)) : '—');
      metric(container, 'Temps comparable', values.observedMs > 0 && Number.isFinite(values.coverage)
        ? percent.format(values.coverage) + ' · ' + duration(values.comparableMs) + ' sur ' + duration(values.observedMs) : '—');
      if (isCommunity()) {
        const score = values.performancePercentile;
        metric(container, 'Performance relative', Number.isFinite(score) ? number.format(score) + '/100' : 'Non calculable',
          'compare-' + context + '-performance-score');
      }
    }

    function contextNote(values) {
      const parts = [];
      if (!(values.observedMs > 0)) parts.push('Aucune mesure observée pour cette sélection.');
      else if (!(values.comparableMs > 0)) parts.push(isCommunity()
        ? 'Aucune référence indépendante publiable dans les mêmes zones et chez les mêmes opérateurs.'
        : 'Aucune portion comparable avec cet autre appareil dans les mêmes zones et chez les mêmes opérateurs.');
      if (values.lowReliability) parts.push('Données insuffisantes pour une conclusion fiable.');
      if (values.nonComparableMs > 0) {
        parts.push(formatDuration(values.nonComparableMs) + ' sans comparaison'
          + (values.outageOnNonComparableMs > 0 ? ', dont ' + formatDuration(values.outageOnNonComparableMs) + ' sans Internet.' : '.'));
      }
      if (values.unknownOperatorMs > 0) parts.push('Opérateur inconnu pendant ' + formatDuration(values.unknownOperatorMs) + '.');
      if (isCommunity() && threshold > 0) {
        parts.push('Seuil de publication de la référence · ' + threshold + (threshold === 1 ? ' compte indépendant.' : ' comptes indépendants.'));
      }
      return parts.join(' ');
    }

    function renderSummary(values) {
      const summary = element('compare-summary');
      metricBlock(element('compare-summary-metrics'), values, 'summary');
      element('compare-summary-note').textContent = contextNote(values);
      summary.hidden = false;
      element('compare-performance-method').hidden = !isCommunity();
      status.textContent = zones.size ? zones.size + (zones.size === 1 ? ' zone visible' : ' zones visibles')
        : 'Aucune zone de comparaison dans cette vue.';
    }

    function clearDiagnosis() {
      element('compare-diagnostic').hidden = true;
      element('compare-diagnostic-note').textContent = '';
      element('compare-diagnostic-zones').replaceChildren();
    }

    function renderDiagnosis() {
      clearDiagnosis();
      if (!diagnosis || !Array.isArray(diagnosis.zones)) return;
      const relative = diagnosis.mode === 'relative' && diagnosis.comparableMs > 0;
      const list = element('compare-diagnostic-zones');
      const coverage = Number.isFinite(diagnosis.coverage) ? percent.format(diagnosis.coverage) : 'indisponible';
      const note = relative
        ? 'Couverture de la comparaison : ' + coverage + '. Temps comparable : ' + formatDuration(diagnosis.comparableMs)
          + '. Temps sans référence : ' + formatDuration(diagnosis.withoutReferenceMs) + '.'
        : 'Aucune référence comparable. Le classement décrit les coupures mesurées sur ce téléphone uniquement.';
      const ranked = [...diagnosis.zones].filter(zone => relative ? zone.excessOutageMs > 0 : zone.outageMs > 0)
        .sort((a, b) => relative ? b.excessOutageMs - a.excessOutageMs
          : b.outageMs - a.outageMs || b.affectedTrips - a.affectedTrips);
      element('compare-diagnostic-title').textContent = relative
        ? 'Zones qui contribuent le plus au temps hors ligne supplémentaire' : 'Coupures observées sur ce téléphone';
      element('compare-diagnostic-note').textContent = !(currentSummary?.observedMs > 0)
        ? 'Aucune observation dans cette vue.'
        : note + (ranked.length ? '' : relative
          ? ' Aucune zone ne présente de temps hors ligne supplémentaire.' : ' Aucune coupure observée dans les zones chargées.');
      for (const zone of ranked) {
        const item = document.createElement('li');
        const index = Array.from(selector.options).findIndex(option => option.value === zone.id);
        const label = document.createElement(index > 0 ? 'button' : 'span');
        label.textContent = (index > 0 ? 'Zone ' + index + ' · ' : '') + (relative ? '+ ' : '')
          + formatDuration(relative ? zone.excessOutageMs : zone.outageMs)
          + (relative ? ' supplémentaires' : ' hors ligne') + ' · Trajets touchés ' + zone.affectedTrips + '/' + zone.trips;
        if (index > 0) {
          label.type = 'button';
          label.className = 'secondary';
          label.addEventListener('click', () => {
            pick(zone.id);
            const detail = element('compare-zone-detail');
            if (!detail.hidden) {
              detail.focus({preventScroll: true});
              detail.scrollIntoView({block: 'nearest'});
            }
          });
        }
        item.append(label);
        list.append(item);
      }
      element('compare-diagnostic').hidden = false;
    }

    function detailsContext(values) {
      const container = element('compare-zone-context');
      const groups = [['Même modèle', values.sameModel], ['Autres modèles', values.otherModels]];
      const available = groups.filter(([, group]) => group?.comparableMs > 0);
      if (available.length) {
        const list = document.createElement('dl');
        list.className = 'metrics compare-context';
        for (const [label, group] of available) {
          metric(list, label, signed(group.excessPoints, 'points') + ' · ' + formatDuration(group.comparableMs) + ' comparables');
        }
        container.append(list);
      }
      if (Array.isArray(values.otherOperators) && values.otherOperators.length) {
        const title = document.createElement('h3');
        title.textContent = 'Autres opérateurs · contexte uniquement';
        const list = document.createElement('ul');
        for (const item of values.otherOperators) {
          const row = document.createElement('li');
          row.textContent = item.label + ' · ' + (Number.isFinite(item.rate) ? percent.format(item.rate) : 'Taux indisponible')
            + ' · ' + formatDuration(item.observedMs) + ' observées';
          list.append(row);
        }
        container.append(title, list);
      }
    }

    function pick(id) {
      if (!visible() || moved || mapRequest) return;
      clearSelection();
      const item = zones.get(id);
      if (!item) return;
      selected = item;
      selector.value = id;
      item.shape.setStyle(zoneStyle(item.cell, true)).bringToFront();
      item.shape.openTooltip();
      element('compare-zone-detail').hidden = false;
      const values = item.cell.metrics;
      metricBlock(element('compare-zone-metrics'), values, 'zone');
      const ranked = diagnosis?.zones?.find(zone => zone.id === id);
      if (ranked) {
        const metrics = element('compare-zone-metrics');
        metric(metrics, 'Durée sans Internet observée', formatDuration(ranked.outageMs));
        metric(metrics, 'Trajets touchés', ranked.affectedTrips + ' sur ' + ranked.trips);
      }
      element('compare-zone-note').textContent = contextNote(values);
      detailsContext(values);
    }

    function recolor() {
      if (!active) return;
      const palette = getComputedStyle(map.getContainer());
      for (const item of zones.values()) item.shape.setStyle(zoneStyle(item.cell, item === selected, palette));
    }

    function stop() {
      moved = false;
      cancelMap();
      facetRequest?.abort();
      facetRequest = null;
      clearMap();
    }

    function setVisible(next) {
      if (shown === next) return;
      shown = next;
      if (!visible()) stop();
      else if (catalogue) fetchViewport();
      else fetchCatalogue();
    }

    function setCommunityAccess(next) {
      if (allowed === next) return;
      allowed = next;
      const wasCommunity = isCommunity();
      if (allowed && catalogue && !catalogue.communityAccess) {
        catalogue = null;
        fetchCatalogue();
        return;
      }
      if (!allowed && wasCommunity) {
        paused = false;
        stop();
      }
      restoreReference();
      if (active && visible() && wasCommunity && !isCommunity() && catalogue) fetchViewport();
    }

    function pauseCommunity(next) {
      if (!isCommunity() || next === paused) return;
      paused = next;
      if (paused) {
        stop();
        status.textContent = '';
      } else if (visible()) {
        if (catalogue) fetchViewport();
        else fetchCatalogue();
      }
    }

    function enter(workspaceVisible) {
      if (active) return;
      active = true;
      shown = workspaceVisible;
      paused = false;
      catalogue = null;
      resetPeriod();
      setOptions(device, [], 'Choisir un téléphone');
      setOptions(operator, [], 'Tous les opérateurs');
      restoreReference();
      feedback.textContent = '';
      status.textContent = '';
      fetchCatalogue();
    }

    function leave() {
      active = false;
      shown = false;
      catalogue = null;
      stop();
      setOptions(device, [], 'Choisir un téléphone');
      setOptions(operator, [], 'Tous les opérateurs');
      restoreReference();
      feedback.textContent = '';
    }

    function refresh() {
      if (!visible()) return;
      stop();
      catalogue = null;
      fetchCatalogue();
    }

    settings.addEventListener('change', change, {signal: bindings.signal});
    settings.addEventListener('submit', event => event.preventDefault(), {signal: bindings.signal});
    selector.addEventListener('change', () => pick(selector.value), {signal: bindings.signal});
    window.addEventListener('networkmapper-themechange', recolor, {signal: bindings.signal});
    map.on('movestart zoomstart', startMove);
    map.on('moveend zoomend resize', endMove);
    return {enter, leave, setVisible, setCommunityAccess, pauseCommunity, refresh,
      dispose() {
        leave();
        bindings.abort();
        map.off('movestart zoomstart', startMove);
        map.off('moveend zoomend resize', endMove);
      }};
  }

  return {create};
})();
