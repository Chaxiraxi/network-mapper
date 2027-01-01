'use strict';

const itineraryComparisons = (() => {
  const day = 86_400_000;
  const decimal = new Intl.NumberFormat('fr-CH', {maximumFractionDigits: 2});
  const percent = new Intl.NumberFormat('fr-CH', {style: 'percent', maximumFractionDigits: 2});
  function duration(ms) {
    if (ms > 0 && ms < 1000) return decimal.format(ms) + ' ms';
    if (ms < 60_000) return decimal.format(ms / 1000) + ' s';
    if (ms < 3_600_000) return decimal.format(ms / 60_000) + ' min';
    return decimal.format(ms / 3_600_000) + ' h';
  }
  const rows = [
    ['tripCount','Trajets', v=>decimal.format(v), false, true],
    ['observedMs','Durée observée', duration, false, true],
    ['outageMs','Durée hors ligne', duration],
    ['cumulativeRate','Taux cumulé hors ligne', v=>percent.format(v), true],
    ['meanTripRate','Moyenne des taux par trajet', v=>percent.format(v), true],
    ['outages','Coupures', v=>decimal.format(v)],
    ['outagesPerHour','Coupures par heure observée', v=>decimal.format(v)+' /h'],
    ['medianOutageMs','Durée médiane d’une coupure', duration],
    ['p95OutageMs','95e percentile de durée', duration],
    ['affectedTrips','Trajets touchés', (v,p)=>decimal.format(v)+' sur '+decimal.format(p.tripCount - p.unknownTrips)+' observés'],
    ['confirmedRecoveries','Reprises de connexion confirmées', v=>decimal.format(v)],
    ['recoveryUnknownTrips','Trajets sans données de reprise', v=>decimal.format(v), false, true],
    ['unknownMs','Durée inconnue', duration, false, true],
    ['unknownTrips','Trajets sans observation', v=>decimal.format(v), false, true],
    ['tripsWithUnknown','Trajets avec temps inconnu', v=>decimal.format(v), false, true],
  ];

  function create({api, onError, signal}) {
    const get = id => document.getElementById(id);
    const panel = get('itinerary-comparison');
    const form = get('itinerary-comparison-form');
    const results = get('itinerary-comparison-results');
    const status = get('itinerary-comparison-status');
    const device = get('itinerary-comparison-device');
    const referenceDevice = get('itinerary-reference-device');
    const direction = get('itinerary-comparison-direction');
    const dates = ['itinerary-comparison-from','itinerary-comparison-to','itinerary-reference-from','itinerary-reference-to'].map(get);
    let group, request, deviceRequest, revision;
    let devicesLoaded = false;

    function clear() {
      request?.abort();
      request = null;
      results.replaceChildren();
      results.hidden = true;
      status.textContent = '';
    }
    async function devices() {
      if (devicesLoaded || deviceRequest || !group) return;
      const token = new AbortController();
      deviceRequest = token;
      try {
        const data = await api('map/filters', {signal: token.signal});
        if (deviceRequest !== token || !group) return;
        const selected = device.value;
        const selectedReference = referenceDevice.value;
        const counts = new Map();
        for (const item of data.devices) counts.set(item.label, (counts.get(item.label) || 0) + 1);
        const options = () => data.devices.map(({label, id}) => new Option(counts.get(label) > 1 ? `${label} · ${id.slice(0, 8)}` : label, id));
        device.replaceChildren(new Option('Tous les appareils', ''), ...options());
        if (data.devices.some(item => item.id === selected)) device.value = selected;
        referenceDevice.replaceChildren(new Option('Même appareil que la période étudiée', '__same'), new Option('Tous les appareils', ''),
          ...options());
        if (selectedReference === '' || data.devices.some(item => item.id === selectedReference)) referenceDevice.value = selectedReference;
        devicesLoaded = !data.indexing;
      } catch (error) {
        if (deviceRequest === token && !token.signal.aborted) onError(error, status);
      } finally {
        if (deviceRequest === token) deviceRequest = null;
      }
    }
    function text(tag, value) {
      const node = document.createElement(tag);
      node.textContent = value;
      return node;
    }
    function paint({primary, reference}, labels, deviceLabels) {
      if (!primary || !reference) throw new Error('Statistiques indisponibles.');
      const key = text('p', '');
      key.className = 'itinerary-period-key';
      key.append(text('span', 'Étudiée · ' + labels[0] + ' → ' + labels[1] + ' · ' + deviceLabels[0]),
        text('span', 'Référence · ' + labels[2] + ' → ' + labels[3] + ' · ' + deviceLabels[1]));
      results.append(key);
      results.append(text('p', 'Le taux cumulé rapporte tout le temps hors ligne au temps observé. La moyenne donne le même poids à chaque trajet observé.'));
      results.append(text('p', 'Le 95e percentile est la durée sous laquelle se situent environ 95 % des coupures. Une reprise est comptée seulement quand le retour de la connexion est confirmé.'));
      for (const [field, label, format, ratio, withoutObservation] of rows) {
        const card = document.createElement('article');
        card.className = 'itinerary-stat';
        card.append(text('h3', label));
        const periods = [primary, reference];
        const values = periods.map(p => p.tripCount > 0 && (withoutObservation || p.observedMs > 0) && Number.isFinite(p[field])
          ? p[field] : null);
        const max = ratio ? 1 : Math.max(0, ...values);
        periods.forEach((period, i) => {
          const line = document.createElement('div');
          line.className = 'itinerary-stat-line';
          const value = values[i];
          line.append(text('span', i ? 'Référence' : 'Étudiée'), text('strong',
            value === null ? 'Indisponible' : format(value, period)));
          if (value !== null && max > 0) {
            const bar = document.createElement('div');
            bar.className = 'itinerary-stat-bar';
            bar.setAttribute('aria-hidden', 'true');
            const fill = document.createElement('i');
            fill.style.width = Math.min(100, 100 * value / max) + '%';
            bar.append(fill);
            line.append(bar);
          }
          card.append(line);
        });
        results.append(card);
      }
      results.hidden = false;
      status.textContent = !primary.tripCount && !reference.tripCount ? 'Aucun trajet dans les deux périodes.'
        : !primary.tripCount ? 'Aucun trajet dans la période étudiée.'
        : !reference.tripCount ? 'Aucun trajet dans la période de référence.' : '';
    }
    async function submit(event) {
      event.preventDefault();
      clear();
      if (!group) return;
      const [start, last, startReference, lastReference] = dates.map(x => x.valueAsNumber);
      if (![start, last, startReference, lastReference].every(Number.isFinite)
          || start > last || startReference > lastReference) {
        status.textContent = 'Choisissez des dates valides pour les deux périodes.';
        return;
      }
      const params = new URLSearchParams({fromMs: start, toMs: last + day,
        referenceFromMs: startReference, referenceToMs: lastReference + day});
      if (device.value) params.set('deviceId', device.value);
      if (referenceDevice.value !== '__same') params.set('referenceDeviceId', referenceDevice.value);
      if (direction.value) params.set('direction', direction.value);
      const labels = dates.map(x => x.value);
      const chosenDevice = device.selectedOptions[0].textContent;
      const deviceLabels = [chosenDevice, referenceDevice.value === '__same'
        ? chosenDevice : referenceDevice.selectedOptions[0].textContent];
      const token = new AbortController();
      request = token;
      status.textContent = 'Calcul des statistiques…';
      try {
        const data = await api('itineraries/' + encodeURIComponent(group) + '/comparison?' + params, {signal: token.signal});
        if (request === token && group && panel.open) paint(data, labels, deviceLabels);
      } catch (error) {
        if (request === token && !token.signal.aborted) onError(error, status);
      } finally {
        if (request === token) request = null;
      }
    }
    form.addEventListener('submit', submit, {signal});
    form.addEventListener('change', clear, {signal});
    get('itinerary-copy-period').addEventListener('click', () => {
      dates[2].value = dates[0].value;
      dates[3].value = dates[1].value;
      clear();
    }, {signal});
    panel.addEventListener('toggle', () => { if (panel.open) devices(); else clear(); }, {signal});
    return {
      pause() { clear(); panel.hidden = true; },
      show(next, nextRevision) {
        if (!next) {
          clear();
          deviceRequest?.abort();
          deviceRequest = null;
          device.replaceChildren(new Option('Tous les appareils', ''));
          referenceDevice.replaceChildren(new Option('Même appareil que la période étudiée', '__same'), new Option('Tous les appareils', ''));
          devicesLoaded = false;
          panel.hidden = true;
          panel.open = false;
          group = null;
          return;
        }
        if (group !== next.id) {
          clear();
          form.reset();
          const end = Math.floor((next.lastMs || Date.now()) / day) * day;
          for (const [index, offset] of [-29, 0, -59, -30].entries()) dates[index].valueAsNumber = end + offset * day;
        } else if (revision !== nextRevision) clear();
        group = next.id;
        revision = nextRevision;
        panel.hidden = false;
      },
    };
  }
  return {create};
})();
