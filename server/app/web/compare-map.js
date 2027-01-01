'use strict';

const comparisonMaps = (() => {
  const dayMs = 86_400_000;
  const settleMs = 180;
  const number = new Intl.NumberFormat('fr-CH', {maximumFractionDigits: 2});
  const percent = new Intl.NumberFormat('fr-CH', {style: 'percent', maximumFractionDigits: 1});
  const confidenceLabels = new Map([['none', 'Non établie'], ['low', 'Faible'], ['moderate', 'Modérée'], ['high', 'Élevée']]);
  const evidenceLabels = new Map([
    ['individual_gap', 'Le téléphone étudié présente davantage de coupures que ses références, y compris celles du même modèle.'],
    ['shared_model_gap', 'Plusieurs exemplaires du même modèle présentent davantage de coupures que les autres modèles chez le même opérateur.'],
    ['same_network_gap', 'Les mesures publiables font ressortir un écart lié au groupe du même opérateur.'],
    ['cross_network_outages', 'Des coupures sont également observées chez d’autres opérateurs dans les zones concernées.'],
    ['conflicting_patterns', 'D’autres portions comparables suggèrent une piste différente.'],
    ['mixed_comparable_evidence', 'Une partie des portions comparables ne fait ressortir aucune piste.'],
    ['personal_recurrence_limited', 'La piste repose sur trop peu de jours ou de trajets de ce téléphone pour une confiance plus élevée.'],
    ['same_network_groups_unavailable', 'Certains groupes du même opérateur ne disposent pas d’une référence publiable suffisante.'],
    ['no_comparable_reference', 'Aucune référence indépendante admissible pour cette comparaison.'],
  ]);

  function signed(value, unit) {
    if (!Number.isFinite(value)) return 'Indisponible';
    if (!value) return '0 ' + unit;
    const magnitude = Math.abs(value);
    return (value > 0 ? '+' : '−') + (magnitude < .01 ? ' < 0,01' : number.format(magnitude)) + ' ' + unit;
  }

  function comparisonCell({id, bounds, geometry, ...metrics}, shared) {
    return {id, bounds, geometry, metrics: compareMetrics(metrics, shared)};
  }

  function difference(metrics) {
    return metrics.comparableMs > 0 ? metrics.excessPoints : null;
  }

  function compareMetrics(source, shared) {
    const {observedMs, outageMs, comparableMs, comparableOutageMs, expectedOutageMs, excessOutageMs,
      excessPoints, excessMinutesPerHour, coverage, lowReliability, nonComparableMs,
      unknownOperatorMs, withoutMatchingContextMs, outageOnNonComparableMs, sameModel, otherModels,
      sameModelOtherNetworks, allNetworks, otherOperators} = source;
    const relative = source.performancePercentile;
    const performancePercentile = shared && comparableMs > 0 && Number.isFinite(relative) && relative >= 0 && relative <= 100
      ? relative : null;
    return {observedMs, outageMs, comparableMs, comparableOutageMs, expectedOutageMs, excessOutageMs,
      excessPoints, excessMinutesPerHour, coverage, lowReliability, nonComparableMs, unknownOperatorMs,
      withoutMatchingContextMs, outageOnNonComparableMs, sameModel, otherModels,
      sameModelOtherNetworks, allNetworks, otherOperators, performancePercentile,
      quality: source.quality, diagnosticDetails: source.diagnosticDetails,
      referenceRate: source.referenceRate, referenceMeanTripRate: source.referenceMeanTripRate,
      hypothesis: shared && source.hypothesis?.recentOnly === true ? source.hypothesis : null};
  }

  function create({map, api, onError, onDenied, formatDuration}) {
    const element = id => document.getElementById(id);
    const settings = element('compare-filters');
    const panel = settings.closest('.map-panel');
    let awaitingPrivateAction = false;
    const representation = element('compare-representation');
    let shownRepresentation = representation.value;
    let heatSamples = new Map();
    const tiles = mapTransport.create(api);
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
    let missingStyle = 'gray';

    function isCommunity() { return reference.value === 'community'; }
    function hasReference() { return isCommunity() || Boolean(otherDevice.value); }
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
      reference.replaceChildren(new Option('Appareil privé', 'personal'));
      if (community) reference.add(new Option('Communauté', 'community'));
      const others = devices.filter(option => option.id !== device.value);
      const previousDevice = otherDevice.value;
      setOptions(otherDevice, others, 'Sans référence');
      if (!otherDevice.value && others.length && (defaultChoice || previousDevice)) otherDevice.value = others[0].id;
      if (community && (previous === 'community' || (defaultChoice && others.length === 0))) {
        reference.value = 'community';
      }
      reflectReference();
    }

    function reflectReference() {
      const shared = isCommunity();
      element('compare-reference-device-field').hidden = shared;
      element('compare-independent-note').hidden = !shared;
    }

    async function fetchCatalogue() {
      if (!visible() || catalogue || facetRequest || awaitingPrivateAction) return;
      feedback.textContent = 'Chargement des appareils et opérateurs…';
      resetSummary(true);
      const request = new AbortController();
      facetRequest = request;
      try {
        const response = await api('compare/filters', {signal: request.signal});
        if (facetRequest !== request || !visible()) return;
        if (!Array.isArray(response?.devices) || !Array.isArray(response.operators)) throw invalid();
        catalogue = {...response, devices: distinguishDevices(response.devices)};
        setOptions(device, catalogue.devices, 'Choisir un téléphone', device.value || catalogue.devices[0]?.id);
        if (!device.value && catalogue.devices.length) device.value = catalogue.devices[0].id;
        setOptions(operator, catalogue.operators, 'Tous');
        restoreReference(true);
        fetchViewport();
      } catch (error) {
        if (facetRequest === request && !request.signal.aborted) {
          resetSummary(false);
          onError(error, feedback);
        }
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
      params.set('grid', representation.value === 'hex' ? 'hex' : 'square');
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
      pinComparisonScroll();
      if (selected) {
        selected.shape.closeTooltip();
        selected.shape.setStyle(zoneStyle(selected.cell));
      }
      selected = null;
      selector.value = '';
      element('compare-zone-detail').hidden = true;
      element('compare-zone-metrics').replaceChildren();
      element('compare-zone-note').textContent = '';
      renderHypothesis('zone', null);
      element('compare-zone-context').replaceChildren();
      element('compare-zone-personal-diagnosis').replaceChildren();
    }

    function clearMap() {
      heatSamples.clear();
      selector.disabled = true;
      clearSelection();
      layer?.remove();
      routeLayers.removeCanvas(renderer);
      layer = null;
      renderer = null;
      zones.clear();
      selector.replaceChildren(new Option('Sélectionner une zone', ''));
      element('compare-zones').hidden = true;
      element('compare-performance-method').hidden = true;
      resetSummary(false);
      element('compare-summary-context').replaceChildren();
      element('compare-summary-personal-diagnosis').replaceChildren();
      renderHypothesis('summary', null);
      currentKey = null;
      currentSummary = null;
      diagnosis = null;
      clearDiagnosis();
      threshold = undefined;
    }

    function invalid() { return new Error('Les données de comparaison sont indisponibles.'); }

    async function fetchViewport() {
      if (!visible() || moved || !catalogue || awaitingPrivateAction) return;
      const params = query();
      if (!params) {
        resetSummary(false);
        status.textContent = '';
        return;
      }
      const key = params.toString();
      if (!isCommunity() && key === currentKey && currentSummary) {
        selector.disabled = !zones.size;
        renderSummary(currentSummary);
        renderDiagnosis();
        return;
      }
      cancelMap();
      clearSelection();
      selector.disabled = true;
      const request = new AbortController();
      mapRequest = request;
      const shared = isCommunity();
      resetSummary(true);
      status.textContent = zones.size ? 'Actualisation de la comparaison…' : 'Chargement de la comparaison…';
      try {
        const scope = new URLSearchParams(params);
        scope.delete('bbox');
        params.set('compute','client');
        let response;
        try {
          response = await tiles.read('compare/map', params, request.signal, scope.toString(), undefined, computeComparison);
        } catch (error) {
          if (!error.localComputation || request.signal.aborted) throw error;
          params.delete('compute');
          response = await tiles.read('compare/map', params, request.signal, scope.toString() + '|fallback');
          if (response?.compute === 'client') throw invalid();
        }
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
        if (shared) tiles.clear();
        clearMap();
        if (shared && (error.status === 403 || error.status === 409)) onDenied();
        else onError(error, status);
      } finally {
        if (mapRequest === request) mapRequest = null;
      }
    }

    async function computeComparison(response, signal) {
      if (response?.compute !== 'client') return response;
      try {
        if (response.inputVersion !== 1) throw new Error('Format de calcul comparatif incompatible.');
        return await mapComputation.compute('comparison', response, signal);
      } catch (error) {
        if (error.name !== 'AbortError') error.localComputation = true;
        throw error;
      }
    }

    function queue() {
      selector.disabled = true;
      if (awaitingPrivateAction) return;
      resetSummary(Boolean(catalogue && device.value));
      clearTimeout(timer);
      timer = setTimeout(fetchViewport, settleMs);
    }

    function change(event) {
      awaitingPrivateAction = false;
      if (event.target === representation) {
        const before = shownRepresentation;
        shownRepresentation = representation.value;
        element('compare-representation-note').textContent = shownRepresentation === 'hex' ? 'Zones hexagonales'
          : shownRepresentation === 'heat' ? 'Chaleur lissée entre zones comparables. Écart exact à la sélection.' : 'Zones carrées';
        if (before !== 'hex' && shownRepresentation !== 'hex' && currentSummary) { recolor(); return; }
      }
      if (event.target === device) restoreReference();
      reflectReference();
      cancelMap();
      clearMap();
      status.textContent = '';
      if (visible()) queue();
    }

    function startMove() {
      if (!visible()) return;
      awaitingPrivateAction = false;
      moved = true;
      selector.disabled = true;
      cancelMap();
      clearSelection();
      resetSummary(Boolean(catalogue && device.value));
      element('compare-summary-context').replaceChildren();
      element('compare-summary-personal-diagnosis').replaceChildren();
      renderHypothesis('summary', null);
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

    function buildHeat(cells, palette) {
      const samples = new Map();
      if (representation.value !== 'heat') return samples;
      for (const cell of cells) {
        const points = difference(cell.metrics);
        if (!Number.isFinite(points)) continue;
        const color = points === 0 ? '--compare-even' : points < 0 ? '--compare-less' : '--compare-more';
        samples.set(cell.id, [palette.getPropertyValue(color).trim(), .22 + .72 * Math.min(1, Math.abs(points) / 20)]);
      }
      return samples;
    }

    function zoneStyle(cell, focused = false, palette = getComputedStyle(map.getContainer())) {
      const points = difference(cell.metrics);
      const {lowReliability} = cell.metrics;
      const unmeasured = !Number.isFinite(points);
      let color = '--compare-missing';
      if (!unmeasured) color = points === 0 ? '--compare-even' : points < 0 ? '--compare-less' : '--compare-more';
      const fill = palette.getPropertyValue(color).trim();
      const strength = unmeasured ? 0 : Math.min(1, Math.abs(points) / 20);
      const heat = !unmeasured && representation.value === 'heat' && routeLayers.heatTile(cell.id, heatSamples);
      return {color: focused ? palette.getPropertyValue('--zone-ring').trim() : fill, fillColor: fill,
        opacity: focused ? 1 : .9, weight: focused ? 3 : 1.3, fillOpacity: unmeasured ? .06 : .37 + strength * .25,
        heat, ...(heat && !focused ? {weight:0} : {}),
        dashArray: unmeasured ? '6 4' : lowReliability ? '2 3' : null,
        ...routeLayers.missingStyle(unmeasured ? missingStyle : 'gray', focused)};
    }

    function draw(cells) {
      const view = personalMaps.viewport(map);
      const lng = map.getCenter().lng;
      const palette = getComputedStyle(map.getContainer());
      heatSamples = buildHeat(cells, palette);
      layer = L.layerGroup().addTo(map);
      renderer = routeLayers.canvasRenderer({pane: 'comparisonZones', padding: .15, followViewport:true});
      const options = [new Option('Sélectionner une zone', '')];
      for (const cell of cells) {
        if (!routeLayers.cellVisible(cell, view)) continue;
        const shape = routeLayers.cellShape(cell, lng, {
          ...zoneStyle(cell, false, palette), renderer, pane: 'comparisonZones', bubblingMouseEvents: false,
        });
        if (!shape) continue;
        shape.addTo(layer);
        const label = document.createElement('span');
        label.textContent = valueSummary(cell.metrics);
        shape.bindTooltip(label);
        shape.on('click', () => pick(cell.id));
        zones.set(cell.id, {cell, shape});
        options.push(new Option('Zone ' + zones.size + ' · ' + label.textContent, cell.id));
      }
      selector.replaceChildren(...options);
      selector.disabled = !zones.size;
      element('compare-zones').hidden = !zones.size;
    }

    function metric(parent, label, value, id, note) {
      const group = document.createElement('div');
      const title = document.createElement('dt');
      const result = document.createElement('dd');
      title.textContent = label;
      result.textContent = value;
      if (id) result.id = id;
      if (note) {
        const detail = document.createElement('small');
        detail.textContent = note;
        result.append(document.createElement('br'), detail);
      }
      group.append(title, result);
      parent.append(group);
    }

    function metricBlock(container, values, context) {
      container.replaceChildren();
      const comparable = values.comparableMs > 0;
      const duration = value => Number.isFinite(value) ? formatDuration(value).replace(/ (?=\S+$)/, '\u00a0') : '—';
      const quality = values.quality;
      const qualityScore = Number.isFinite(quality?.score) ? number.format(quality.score) + '/100' : 'Non calculable';
      const qualityNote = [quality?.partial && 'Partielle', quality?.estimated && 'Débit estimé'].filter(Boolean).join(' · ');
      metric(container, 'Qualité absolue', qualityScore, 'compare-' + context + '-quality-score', qualityNote);
      const score = values.performancePercentile;
      metric(container, 'Performance relative communautaire', Number.isFinite(score) ? number.format(score) + '/100' : 'Non calculable',
        'compare-' + context + '-performance-score');
      metric(container, 'Temps hors ligne · total personnel', values.observedMs > 0 && Number.isFinite(values.outageMs)
        ? duration(values.outageMs) + ' sur ' + duration(values.observedMs) : 'Indisponible');
      if (!hasReference()) {
        const cut = values.diagnosticDetails?.outageCount;
        metric(container, 'Coupures observées', Number.isFinite(cut) ? number.format(cut) : 'Indisponible');
        return;
      }
      metric(container, 'Temps comparable', values.observedMs > 0
        ? percent.format(comparable ? values.comparableMs / values.observedMs : 0) + ' · '
          + duration(comparable ? values.comparableMs : 0) + ' sur ' + duration(values.observedMs) : '—');
      const extra = context === 'summary' ? element('compare-summary-secondary') : container;
      if (context === 'summary') extra.hidden = !comparable;
      if (!comparable) return;
      metric(extra, 'Écart de temps hors ligne', signed(difference(values), 'points'));
      metric(extra, 'Écart par heure comparable', signed(values.excessMinutesPerHour, 'min/h'));
      metric(extra, 'Temps coupé réel / attendu · part comparable', comparable
        ? duration(values.comparableOutageMs) + ' / ' + duration(values.expectedOutageMs) : '—');
      const excess = values.excessOutageMs;
      metric(extra, 'Différence de temps coupé · part comparable', comparable && Number.isFinite(excess)
        ? (excess > 0 ? '+\u00a0' : excess < 0 ? '−\u00a0' : '') + duration(Math.abs(excess)) : '—');
    }

    const shortRate = value => Number.isFinite(value) && value >= 0 && value <= 1 ? percent.format(value) : 'Indisponible';
    const ratePair = (rate, mean) => 'Temps hors ligne ' + shortRate(rate) + ' · Moyenne par trajet ' + shortRate(mean);

    function renderPersonalDiagnosis(context, values) {
      const data = values.diagnosticDetails;
      const target = element('compare-' + context + '-personal-diagnosis');
      const open = target.firstElementChild?.open || false;
      target.replaceChildren();
      const panel = document.createElement('details');
      panel.className = 'score-method';
      panel.open = open;
      const label = document.createElement('summary');
      label.textContent = 'Détails du diagnostic';
      const note = document.createElement('p');
      note.className = 'muted';
      note.textContent = 'Mesures du téléphone sélectionné. ' + (data?.partial ? 'Données partielles. ' : '')
        + 'Le 95e percentile est la durée sous laquelle se situent environ 95 % des coupures.';
      const list = document.createElement('dl');
      list.className = 'metrics compare-context';
      const rateList = document.createElement('dl');
      rateList.className = 'metrics compare-context';
      metric(rateList, 'Téléphone · toute la sélection', ratePair(data?.rate, data?.meanTripRate));
      if (hasReference()) metric(rateList, 'Référence principale · portions comparables',
        ratePair(values.referenceRate, values.referenceMeanTripRate));
      const method = document.createElement('p');
      method.className = 'muted';
      method.textContent = 'Le premier taux rapporte le temps hors ligne au temps observé. La moyenne donne le même poids à chaque trajet. La référence pondère les téléphones à égalité et ramène chaque contexte au temps comparable de votre téléphone. Ces taux sont distincts de l’écart en points et du temps attendu.';
      const measure = (value, unit = '') => Number.isFinite(value) ? number.format(value) + (unit ? '\u00a0' + unit : '') : 'Indisponible';
      const duration = value => Number.isFinite(value) ? formatDuration(value).replace(/ (?=\S+$)/, '\u00a0') : 'Indisponible';
      const rate = (value, source) => measure(value, 'Mbit/s') + (Number.isFinite(value) && source === 'estimated' ? ' · Estimé' : '');
      metric(list, 'Coupures', measure(data?.outageCount));
      metric(list, 'Fréquence des coupures', measure(data?.outagesPerHour, '/h'));
      metric(list, 'Durée médiane', duration(data?.medianOutageMs));
      metric(list, '95e percentile de durée', duration(data?.p95OutageMs));
      metric(list, 'Trajets touchés', data?.trips > 0 && Number.isFinite(data?.affectedTripRate)
        ? measure(data.affectedTrips) + ' sur ' + measure(data.trips) + ' · ' + percent.format(data.affectedTripRate) : 'Indisponible');
      metric(list, 'Reprises confirmées', measure(data?.confirmedRecoveries));
      metric(list, 'Signal médian', measure(data?.signalDbm, 'dBm'));
      metric(list, 'Latence moyenne au repos', measure(data?.idleLatencyMs, 'ms'));
      metric(list, 'Débit descendant', rate(data?.downloadMbps, data?.downloadSource));
      metric(list, 'Débit montant', rate(data?.uploadMbps, data?.uploadSource));
      panel.append(label, rateList, method, note, list);
      target.append(panel);
    }

    function contextNote(values) {
      if (!hasReference()) return otherDevice.options.length > 1
        ? 'Choisissez un autre appareil pour comparer ces mesures.' : 'Aucun autre appareil personnel disponible pour comparer ces mesures.';
      if (!(values.observedMs > 0)) return 'Aucune mesure observée pour cette sélection.';
      if (!(values.comparableMs > 0)) return isCommunity()
        ? 'Aucune référence communautaire publiable dans les mêmes conditions.'
        : 'Aucune portion comparable avec l’appareil choisi.';
      const parts = [];
      if (values.lowReliability) parts.push('Données insuffisantes pour une conclusion fiable.');
      if (values.nonComparableMs > 0) {
        parts.push(formatDuration(values.nonComparableMs) + ' sans comparaison'
          + (values.outageOnNonComparableMs > 0 ? ', dont ' + formatDuration(values.outageOnNonComparableMs) + ' sans Internet.' : '.'));
      }
      if (values.unknownOperatorMs > 0) parts.push('Opérateur inconnu pendant ' + formatDuration(values.unknownOperatorMs) + '.');
      if (values.withoutMatchingContextMs > 0) parts.push('Opérateur connu, sans référence publiable dans les mêmes conditions pendant '
        + formatDuration(values.withoutMatchingContextMs) + '.');
      if (isCommunity() && threshold > 0) {
        parts.push('Seuil de publication de la référence · ' + threshold + (threshold === 1 ? ' compte indépendant.' : ' comptes indépendants.'));
      }
      return parts.join(' ');
    }

    function pinComparisonScroll() {
      if (!active || !shown) return;
      const mapRect = map.getContainer().getBoundingClientRect();
      if (mapRect.top >= window.innerHeight || mapRect.bottom <= 0) return;
      // Clearing details below the map must not shorten the document under a scrolled viewport.
      const floor = window.scrollY > 0 ? window.innerHeight - panel.getBoundingClientRect().top : 0;
      panel.style.minHeight = floor > 0 ? Math.ceil(floor) + 'px' : '';
    }

    function resetSummary(busy) {
      pinComparisonScroll();
      const metrics = element('compare-summary-metrics');
      metricBlock(metrics, {}, 'summary');
      for (const value of metrics.querySelectorAll('dd')) value.textContent = '—';
      element('compare-summary').setAttribute('aria-busy', String(busy));
      element('compare-summary-note').textContent = '';
      element('compare-summary-secondary').replaceChildren();
      element('compare-summary-secondary').hidden = true;
    }

    function renderSummary(values) {
      element('compare-summary-secondary').replaceChildren();
      metricBlock(element('compare-summary-metrics'), values, 'summary');
      element('compare-summary-note').textContent = contextNote(values);
      renderReferenceGroups(element('compare-summary-context'), values);
      renderPersonalDiagnosis('summary', values);
      renderHypothesis('summary', values.hypothesis);
      element('compare-summary').setAttribute('aria-busy', 'false');
      element('compare-performance-method').hidden = !isCommunity();
      status.textContent = zones.size ? zones.size + (zones.size === 1 ? ' zone visible' : ' zones visibles')
        : 'Aucune zone de comparaison dans cette vue.';
    }

    function renderHypothesis(context, hypothesis) {
      const panel = element('compare-' + context + '-hypothesis');
      panel.replaceChildren();
      const utcToday = Math.floor(Date.now() / dayMs) * dayMs;
      panel.hidden = !(hypothesis?.comparableMs > 0) || !Number.isSafeInteger(hypothesis.accounts) || hypothesis.accounts < 1
        || !isCommunity() || to.valueAsNumber < utcToday - 89 * dayMs;
      if (panel.hidden) return;
      const hints = {
        local_coverage: 'Couverture locale possiblement faible. Plusieurs appareils rencontrent des coupures dans les mêmes zones, même sans temps hors ligne supplémentaire pour ce téléphone.',
        operator: 'Couverture de l’opérateur à examiner. Les écarts entre opérateurs suggèrent une piste, avec des conditions de trajet potentiellement différentes.',
        phone: 'Téléphone à examiner. Sur les portions comparables du même opérateur, votre téléphone subit davantage de coupures que les appareils de référence, y compris ceux du même modèle.',
        phone_model: 'Modèle à examiner. Votre téléphone et d’autres exemplaires du même modèle subissent davantage de coupures que les autres modèles chez le même opérateur.',
        undetermined: 'Piste indéterminée. Les mesures ne permettent pas de distinguer l’effet de la zone, de l’opérateur ou du modèle.',
      };
      const title = document.createElement('h3');
      title.textContent = 'Hypothèse de diagnostic';
      const detail = document.createElement('p');
      const confidence = confidenceLabels.has(hypothesis.confidence) ? hypothesis.confidence : 'none';
      detail.textContent = confidence === 'none' ? hints.undetermined : hints[hypothesis.kind] || hints.undetermined;
      const level = document.createElement('p');
      level.className = 'hypothesis-confidence';
      level.textContent = 'Confiance · ' + confidenceLabels.get(confidence);
      const count = (value, noun) => number.format(value) + ' ' + noun + (value === 1 ? '' : 's');
      const sample = document.createElement('p');
      sample.className = 'muted hypothesis-sample';
      const basis = [[hypothesis.days, 'jour'], [hypothesis.trips, 'trajet'], [hypothesis.accounts, 'compte']]
        .filter(([value]) => Number.isSafeInteger(value) && value > 0)
        .map(([value, noun]) => count(value, noun) + (noun === 'compte' ? (value === 1 ? ' distinct' : ' distincts') : ''));
      sample.textContent = 'Référence indépendante · ' + basis.join(' · ');
      const limit = document.createElement('p');
      limit.className = 'muted';
      limit.textContent = '90 derniers jours · ' + formatDuration(hypothesis.comparableMs || 0)
        + ' comparables. Cette piste ne permet pas d’établir la cause des coupures ni un défaut matériel.';
      panel.append(title, level, detail, sample, limit);
      const evidence = document.createElement('details');
      evidence.className = 'hypothesis-evidence';
      const evidenceTitle = document.createElement('summary');
      evidenceTitle.textContent = 'Éléments et limites';
      evidence.append(evidenceTitle);
      for (const [label, keys] of [['Éléments à l’appui', hypothesis.supporting], ['Éléments qui nuancent', hypothesis.contradicting]]) {
        const texts = Array.isArray(keys) ? [...new Set(keys)].map(key => evidenceLabels.get(key)).filter(Boolean) : [];
        const subheading = document.createElement('h4');
        subheading.textContent = label;
        const list = document.createElement('ul');
        for (const text of texts.length ? texts : ['Aucun élément publiable pour cette sélection.']) {
          const item = document.createElement('li');
          item.textContent = text;
          list.append(item);
        }
        evidence.append(subheading, list);
      }
      panel.append(evidence);
      const matching = [
        ['utc_slot', 'créneau UTC de quatre heures'], ['movement', 'déplacement'],
        ['direction', 'direction pour les portions en mouvement'],
      ].filter(([key]) => hypothesis.matching?.includes(key)).map(([, label]) => label);
      if (matching.length) {
        const row = document.createElement('p');
        row.textContent = 'Rapprochements utilisés · ' + matching.join(', ') + '.';
        panel.append(row);
      }
      const method = document.createElement('details');
      const summary = document.createElement('summary');
      summary.textContent = 'Comment les groupes sont comparés';
      const groups = document.createElement('p');
      groups.textContent = 'La comparaison privilégie le même modèle chez le même opérateur, puis les autres modèles chez cet opérateur. Le même modèle chez d’autres opérateurs et l’ensemble des appareils servent de contexte.';
      method.append(summary, groups);
      panel.append(method);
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

    function renderReferenceGroups(container, values) {
      container.replaceChildren();
      if (!isCommunity()) return;
      const panel = document.createElement('details');
      panel.className = 'score-method';
      const heading = document.createElement('summary');
      heading.textContent = 'Références par modèle et par réseau';
      const list = document.createElement('dl');
      list.className = 'metrics compare-context';
      const groups = [
        ['Même modèle · même opérateur', values.sameModel, false],
        ['Autres modèles · même opérateur', values.otherModels, false],
        ['Même modèle · autres opérateurs', values.sameModelOtherNetworks, true],
        ['Tous modèles · tous réseaux', values.allNetworks, true],
      ];
      for (const [label, group, contextual] of groups) {
        const informational = contextual || group?.informational === true;
        const available = group?.comparableMs > 0 && Number.isFinite(group.referenceRate);
        const facts = available ? [ratePair(group.referenceRate, group.referenceMeanTripRate),
          formatDuration(group.comparableMs) + (informational ? ' de contexte' : ' comparables'),
          'Confiance ' + (confidenceLabels.get(group.confidence) || 'non établie').toLowerCase()] : ['Référence non publiable'];
        if (available && !informational && Number.isFinite(group.excessPoints)) facts.push(signed(group.excessPoints, 'points'));
        metric(list, label + (informational ? ' · contexte uniquement' : ''), facts.join(' · '));
      }
      panel.append(heading, list);
      container.append(panel);
      if (isCommunity() && Array.isArray(values.otherOperators) && values.otherOperators.length) {
        const title = document.createElement('h3');
        title.textContent = 'Autres opérateurs · contexte uniquement';
        if (!(values.comparableMs > 0)) {
          const limit = document.createElement('p');
          limit.className = 'muted';
          limit.textContent = 'Sans référence du même opérateur, ces mesures ne permettent pas de distinguer un problème de réseau d’un problème de téléphone.';
          panel.append(title, limit);
        } else panel.append(title);
        const list = document.createElement('ul');
        for (const item of values.otherOperators) {
          const row = document.createElement('li');
          row.textContent = item.label + ' · ' + ratePair(item.referenceRate ?? item.rate, item.referenceMeanTripRate)
            + ' · ' + formatDuration(item.observedMs) + ' rapprochables pour ce téléphone';
          list.append(row);
        }
        panel.append(list);
      }
    }

    function pick(id) {
      if (!visible() || selector.disabled || moved || mapRequest) return;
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
      renderPersonalDiagnosis('zone', values);
      element('compare-zone-note').textContent = contextNote(values);
      renderHypothesis('zone', values.hypothesis);
      renderReferenceGroups(element('compare-zone-context'), values);
    }

    function recolor() {
      if (!active) return;
      const palette = getComputedStyle(map.getContainer());
      heatSamples = buildHeat(Array.from(zones.values(), item => item.cell), palette);
      for (const item of zones.values()) item.shape.setStyle(zoneStyle(item.cell, item === selected, palette));
    }

    function stop() {
      tiles.clear();
      moved = false;
      cancelMap();
      facetRequest?.abort();
      facetRequest = null;
      clearMap();
      if (!active || !shown) panel.style.minHeight = '';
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
        awaitingPrivateAction = true;
        paused = false;
        stop();
      }
      restoreReference();
      if (active && wasCommunity && !isCommunity()) {
        status.textContent = 'L’accès communautaire a pris fin. Modifiez un filtre ou déplacez la carte pour consulter vos mesures personnelles.';
      }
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
      awaitingPrivateAction = false;
      shown = workspaceVisible;
      paused = false;
      catalogue = null;
      resetPeriod();
      setOptions(device, [], 'Choisir un téléphone');
      setOptions(operator, [], 'Tous');
      restoreReference();
      feedback.textContent = '';
      status.textContent = '';
      element('compare-summary-extra').hidden = false;
      resetSummary(true);
      fetchCatalogue();
    }

    function leave() {
      active = false;
      shown = false;
      catalogue = null;
      stop();
      element('compare-summary-extra').hidden = true;
      setOptions(device, [], 'Choisir un téléphone');
      setOptions(operator, [], 'Tous');
      restoreReference();
      feedback.textContent = '';
    }

    function refresh() {
      if (!visible() || awaitingPrivateAction) return;
      stop();
      mapComputation.clear();
      catalogue = null;
      fetchCatalogue();
    }

    function revalidate() {
      if (visible() && !isCommunity()) {
        clearMap();
        fetchViewport();
      }
    }

    settings.addEventListener('change', change, {signal: bindings.signal});
    settings.addEventListener('submit', event => event.preventDefault(), {signal: bindings.signal});
    selector.addEventListener('change', () => pick(selector.value), {signal: bindings.signal});
    window.addEventListener('networkmapper-themechange', recolor, {signal: bindings.signal});
    map.on('movestart zoomstart', startMove);
    map.on('moveend zoomend resize', endMove);
    return {enter, leave, setVisible, setCommunityAccess, pauseCommunity, refresh, revalidate,
      preferences(value) { missingStyle = value.missingStyle; recolor(); },
      dispose() {
        leave();
        mapComputation.clear();
        representation.value = 'square';
        element('compare-representation-note').textContent = 'Zones carrées';
        bindings.abort();
        map.off('movestart zoomstart', startMove);
        map.off('moveend zoomend resize', endMove);
      }};
  }

  return {create};
})();
