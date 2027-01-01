'use strict';

const portabilityViews = (() => {
  const limit = 2048;
  const maxBytes = 256 * 1024 * 1024;
  const unidentified = 'Sans appareil associé';

  function create({api, onError, onChange, formatDate, contributes}) {
    const get = id => document.getElementById('portability-' + id);
    const dialog = get('dialog');
    const form = get('form');
    const fileInput = get('file');
    const status = get('status');
    const importList = get('import-list');
    const exportList = get('export-list');
    const device = get('device');
    const tripStatus = get('trip-status');
    const lifetime = new AbortController();
    const selected = new Set();
    const displayed = new Set();
    let mode, request, directRequest, trip, archive, preview, offset, completed, writing;
    const listen = (node, type, handler) => node.addEventListener(type, handler, {signal: lifetime.signal});
    const node = (tag, value) => Object.assign(document.createElement(tag), {textContent: value});
    const textDate = item => Number.isFinite(item.startedUtcMs) ? formatDate(item.startedUtcMs) : 'Date inconnue';
    const confirm = () => get('confirm-' + mode);
    const consequences = () => 'La synchronisation Android pourra restaurer un trajet rattaché sur l’appareil associé. Un trajet sans appareil reste dans votre espace privé Web.' +
      (contributes() ? ' Votre participation est active. Les mesures admissibles peuvent alimenter les agrégats communautaires après import ou changement de rattachement.' : '');

    function clear() {
      request?.abort();
      request = null;
      archive = preview = null;
      fileInput.value = '';
      fileInput.disabled = false;
      get('preview').disabled = true;
      device.replaceChildren();
      get('batch').hidden = true;
      importList.replaceChildren();
      exportList.replaceChildren();
      selected.clear();
      displayed.clear();
      offset = 0;
      completed = false;
      writing = false;
    }

    function updateActions() {
      get('preview').disabled = !fileInput.files.length || Boolean(request) || completed;
      fileInput.disabled = Boolean(request);
      get('export-more').hidden = offset === null;
      get('export-more').disabled = Boolean(request);
      get('select-visible').disabled = Boolean(request) || !displayed.size;
      get('close').disabled = writing;
      if (!mode) return;
      confirm().disabled = Boolean(request) || completed ||
        (mode === 'import' && (!preview?.length || !preview.some(item => item.statusOnServer === 'new') ||
          preview.some(item => ['deleted','conflict'].includes(item.statusOnServer)) ||
          [...importList.querySelectorAll('select')].some(select => select.value === '__choose'))) ||
        (mode === 'export' && !selected.size) || (mode === 'device' && !device.options.length);
    }

    function report(error, target, context) {
      if (error.status === 401) return onError(error, target);
      if (error.status === 413) target.textContent = 'L’archive dépasse la taille ou le nombre de trajets autorisé.';
      else if (error.status === 409 && context === 'import') target.textContent = 'Un trajet existe déjà avec un autre contenu, a été supprimé définitivement ou a changé depuis l’aperçu. Examinez à nouveau le ZIP.';
      else if (error.status === 410) target.textContent = 'Ce trajet a été supprimé définitivement.';
      else if (error.status === 400 && context === 'preview') target.textContent = 'Le ZIP Android est invalide ou incomplet. Vérifiez le fichier exporté.';
      else if (error.status === 404) target.textContent = 'Ce trajet ou appareil n’est plus disponible.';
      else onError(error, target);
    }

    async function run(action, message, context = mode, writes = false) {
      if (request || !dialog.open) return;
      const controller = new AbortController();
      request = controller;
      writing = writes;
      const live = () => request === controller && dialog.open;
      status.textContent = message;
      updateActions();
      try {
        await action(controller.signal, live);
      } catch (error) {
        if (live()) report(error, status, context);
      } finally {
        if (request === controller) {
          request = null;
          writing = false;
          updateActions();
        }
      }
    }

    function open(next) {
      clear();
      mode = next;
      status.textContent = '';
      get('title').textContent = {import:'Importer des trajets',export:'Exporter des trajets',device:'Modifier le rattachement'}[mode];
      for (const key of ['import','export','device']) {
        get(key === 'device' ? 'attachment' : key).hidden = key !== mode;
        get('confirm-' + key).hidden = key !== mode;
      }
      get('consequences').hidden = mode === 'export';
      get('consequences').textContent = consequences();
      dialog.showModal();
      updateActions();
    }

    function fillDevices(select, devices, chosen, waiting = false) {
      const counts = new Map();
      for (const item of devices) counts.set(item.label, (counts.get(item.label) || 0) + 1);
      select.replaceChildren();
      if (waiting) {
        const prompt = new Option('Choisir un rattachement', '__choose');
        prompt.disabled = true;
        select.append(prompt);
      }
      select.append(new Option(unidentified, ''), ...devices.map(({id,label}) =>
        new Option(counts.get(label) > 1 ? label + ' · ' + id.slice(0,8) : label, id)));
      select.value = [...select.options].some(option => option.value === chosen) ? chosen : '';
    }

    function renderPreview(data) {
      preview = data.trips;
      importList.replaceChildren();
      get('batch').hidden = !preview.some(item => item.statusOnServer === 'new' && item.attachment !== 'identified');
      fillDevices(get('batch-device'), data.devices, '', false);
      for (const item of preview) {
        const line = node('li', '');
        line.append(node('strong', textDate(item)), node('span', [item.device, item.status === 'interrupted' ? 'Interrompu' : 'Terminé'].filter(Boolean).join(' · ')));
        if (item.statusOnServer !== 'new') {
          line.append(node('span', {already_exists:'Déjà présent, aucune copie ajoutée',conflict:'Même identifiant, contenu différent',deleted:'Supprimé définitivement'}[item.statusOnServer] || 'Indisponible'));
        } else {
          const select = document.createElement('select');
          const needsChoice = item.attachment === 'model';
          const identified = item.attachment === 'identified' && item.deviceId;
          const label = node('label', needsChoice ? 'Modèle reconnu. Confirmez le rattachement.' : identified
            ? 'Appareil reconnu. Vérifiez le rattachement.' : 'Aucun appareil reconnu. Rattachement facultatif.');
          select.dataset.uuid = item.uuid;
          fillDevices(select, data.devices, needsChoice ? '__choose' : identified || '', needsChoice);
          label.append(select);
          line.append(label);
        }
        importList.append(line);
      }
      status.textContent = !preview.length ? 'Aucun trajet trouvé dans le fichier.'
        : preview.some(item => ['deleted','conflict'].includes(item.statusOnServer)) ? 'L’import est bloqué par un trajet supprimé définitivement ou en conflit.'
        : preview.every(item => item.statusOnServer === 'already_exists') ? 'Tous les trajets sont déjà présents.'
        : 'Vérifiez le rattachement avant de confirmer.';
    }

    function loadExport() {
      run(async (signal, live) => {
        const page = await api('trips?offset=' + offset, {signal});
        if (!live()) return;
        for (const item of page.trips) {
          if (displayed.has(item.uuid)) continue;
          displayed.add(item.uuid);
          const label = node('label', '');
          const input = document.createElement('input');
          input.type = 'checkbox';
          input.value = item.uuid;
          label.append(input, node('span', [textDate(item),item.device].filter(Boolean).join(' · ')));
          const line = node('li', '');
          line.append(label);
          exportList.append(line);
        }
        offset = page.nextOffset;
        status.textContent = exportList.children.length ? selectionMessage() : 'Aucun trajet à exporter.';
      }, 'Chargement des trajets…');
    }

    async function download(uuids, signal, live) {
      const blob = await api('portability/export', {method:'POST', body:JSON.stringify({uuids}), zip:true, signal});
      if (!live()) return false;
      const url = URL.createObjectURL(blob);
      const link = document.createElement('a');
      link.href = url;
      link.download = uuids.length === 1 ? 'network-mapper-' + uuids[0] + '.zip' : 'network-mapper-trajets.zip';
      document.body.append(link);
      link.click();
      link.remove();
      setTimeout(() => URL.revokeObjectURL(url), 60_000);
      return true;
    }

    listen(get('open-import'), 'click', () => open('import'));
    listen(get('open-export'), 'click', () => { open('export'); loadExport(); });
    listen(get('export-more'), 'click', loadExport);
    const selectionMessage = () => selected.size === 1 ? '1 trajet sélectionné' : selected.size + ' trajets sélectionnés';
    listen(get('select-visible'), 'click', () => {
      for (const input of exportList.querySelectorAll('input')) {
        if (selected.size >= limit) break;
        input.checked = true;
        selected.add(input.value);
      }
      status.textContent = selectionMessage();
      updateActions();
    });
    listen(get('apply-batch'), 'click', () => {
      for (const select of importList.querySelectorAll('select')) {
        if (!select.dataset.reviewed && (!select.value || select.value === '__choose')) {
          select.value = get('batch-device').value;
          select.dataset.reviewed = '1';
        }
      }
      updateActions();
    });
    listen(exportList, 'change', event => {
      const input = event.target;
      if (input.type !== 'checkbox') return;
      if (!input.checked) selected.delete(input.value);
      else if (selected.size < limit) selected.add(input.value);
      else {
        input.checked = false;
        status.textContent = 'La sélection est limitée à 2 048 trajets.';
        return;
      }
      status.textContent = selected.size ? selectionMessage() : 'Sélectionnez les trajets à exporter.';
      updateActions();
    });
    listen(fileInput, 'change', () => {
      archive = preview = null;
      completed = false;
      importList.replaceChildren();
      get('batch').hidden = true;
      status.textContent = '';
      updateActions();
    });
    listen(importList, 'change', event => {
      event.target.dataset.reviewed = '1';
      updateActions();
    });
    listen(get('preview'), 'click', () => {
      archive = fileInput.files[0];
      preview = null;
      importList.replaceChildren();
      get('batch').hidden = true;
      if (!archive || !archive.size || archive.size > maxBytes) {
        status.textContent = 'Choisissez un ZIP non vide de 256 Mio au plus.';
        return;
      }
      run(async (signal, live) => {
        const data = await api('portability/preview', {method:'POST', body:archive, signal});
        if (live()) renderPreview(data);
      }, 'Examen de l’archive…', 'preview');
    });
    listen(get('edit-device'), 'click', () => {
      if (!trip) return;
      open('device');
      run(async (signal, live) => {
        const data = await api('portability/devices', {signal});
        if (!live()) return;
        fillDevices(device, data.devices, trip.deviceId || '');
        status.textContent = data.devices.length ? '' : 'Aucun appareil reconnu pour ce compte.';
      }, 'Chargement des appareils…');
    });
    listen(form, 'submit', event => {
      event.preventDefault();
      if (!mode || confirm().disabled) return;
      if (mode === 'export') {
        run(async (signal, live) => {
          if (await download([...selected], signal, live)) status.textContent = 'Téléchargement lancé.';
        }, 'Préparation du téléchargement…');
      } else if (mode === 'import') {
        const assignments = Object.fromEntries([...importList.querySelectorAll('select')]
          .map(select => [select.dataset.uuid, select.value || null]));
        const input = new FormData();
        input.append('archive', archive);
        input.append('assignments', JSON.stringify(assignments));
        run(async (signal, live) => {
          const result = await api('portability/import', {method:'POST', body:input, signal});
          if (!live()) return;
          completed = true;
          status.textContent = 'Importés : ' + result.imported + ' · Déjà présents : ' + result.unchanged;
          onChange();
        }, 'Import des trajets…', 'import', true);
      } else if (trip) {
        run(async (signal, live) => {
          await api('portability/trips/' + encodeURIComponent(trip.uuid) + '/device', {
            method:'PATCH', body:JSON.stringify({deviceId:device.value || null}), signal
          });
          if (!live()) return;
          completed = true;
          status.textContent = 'Rattachement enregistré.';
          onChange();
        }, 'Enregistrement du rattachement…', 'device', true);
      }
    });
    listen(device, 'change', () => { completed = false; updateActions(); });
    listen(dialog, 'cancel', event => { if (writing) event.preventDefault(); });
    listen(dialog, 'close', () => {
      if (dialog.open) return;
      mode = null;
      clear();
    });
    listen(get('download-trip'), 'click', async () => {
      if (!trip || directRequest) return;
      const controller = new AbortController();
      directRequest = controller;
      const live = () => directRequest === controller;
      tripStatus.textContent = 'Préparation du téléchargement…';
      get('download-trip').disabled = true;
      try {
        if (await download([trip.uuid], controller.signal, live)) tripStatus.textContent = 'Téléchargement lancé.';
      } catch (error) {
        if (live()) report(error, tripStatus, 'export');
      } finally {
        if (live()) {
          directRequest = null;
          get('download-trip').disabled = false;
        }
      }
    });
    function setTrip(next) {
      trip = next;
      directRequest?.abort();
      directRequest = null;
      tripStatus.textContent = '';
      get('download-trip').disabled = !trip;
      get('edit-device').disabled = !trip;
    }
    return {setTrip, dispose() {
      setTrip(null);
      clear();
      if (dialog.open) dialog.close();
      lifetime.abort();
    }};
  }
  return {create};
})();
