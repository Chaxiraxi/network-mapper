'use strict';

const deviceViews = (() => {
  function create({api, onError, formatDate}) {
    const list = document.getElementById('device-profiles-list');
    const status = document.getElementById('device-profiles-status');
    const button = document.getElementById('device-profiles-refresh');
    let request, visible = false;
    const createNode = (tag, text) => Object.assign(document.createElement(tag), {textContent:text});
    const date = ms => Number.isFinite(ms) ? formatDate(ms) : 'Inconnue';
    const uptime = ms => {
      if (!Number.isFinite(ms)) return 'Inconnu';
      const minutes = Math.floor(ms / 60000);
      if (minutes < 1) return 'Moins d’une minute';
      return [Math.floor(minutes / 1440) + ' j', Math.floor(minutes / 60) % 24 + ' h', minutes % 60 + ' min'].join(' ');
    };
    function catalog(item) {
      if (!item.catalog?.releaseDate) return createNode('dd', 'Inconnue');
      const details = [item.catalog.name, item.catalog.market, item.catalog.releaseDate].filter(Boolean).join(' · ');
      const value = createNode('dd', details);
      try {
        const url = new URL(item.catalog.sourceUrl);
        if (url.protocol === 'https:' || url.protocol === 'http:') {
          const link = createNode('a', 'Source');
          link.href = url;
          link.target = '_blank';
          link.rel = 'noopener noreferrer';
          value.append(' · ', link);
        }
      } catch { /* A release date can be shown without a valid external link. */ }
      return value;
    }
    function render(devices) {
      list.replaceChildren();
      for (const item of devices) {
        const row = document.createElement('li');
        const heading = createNode('h3', (item.label || 'Appareil') + ' · ' + item.id.slice(0, 8));
        const values = document.createElement('dl');
        const props = [
          ['Fabricant', item.manufacturer || 'Inconnu'],
          ['Modèle', item.model || 'Inconnu'],
          ['Version Android', item.systemVersion || 'Inconnue'],
          ['Disponibilité du modèle (marché indiqué)', catalog(item)],
          ['Installation de l’application', date(item.firstInstallAtMs)],
          ['Première mesure encore associée', date(item.firstMeasurementAtMs)],
          ['Temps depuis redémarrage au dernier relevé', uptime(item.uptimeMs)],
          ['Profil relevé le', date(item.profileObservedAtMs)],
          ['Âge physique et dernière réinitialisation', 'Inconnus'],
        ];
        for (const [label, value] of props) values.append(createNode('dt', label), typeof value === 'string' ? createNode('dd', value) : value);
        row.append(heading, values);
        list.append(row);
      }
      status.textContent = devices.length ? '' : 'Aucun appareil associé pour le moment.';
    }
    async function load() {
      if (!visible || request) return;
      const controller = new AbortController();
      request = controller;
      status.textContent = 'Chargement des appareils…';
      button.disabled = true;
      try {
        const data = await api('devices', {signal:controller.signal});
        if (request === controller) render(data.devices);
      } catch (error) {
        if (request === controller) onError(error, status);
      } finally {
        if (request === controller) {
          request = null;
          button.disabled = false;
        }
      }
    }
    function setVisible(next) {
      if (visible === next) return;
      visible = next;
      if (visible) load();
      else {
        request?.abort();
        request = null;
        list.replaceChildren();
        status.textContent = '';
        button.disabled = false;
      }
    }
    button.addEventListener('click', load);
    return {setVisible, dispose() {
      setVisible(false);
      button.removeEventListener('click', load);
    }};
  }
  return {create};
})();
