'use strict';

const element = id => document.getElementById(id);
const accountDialog = element('account-dialog');
const deleteDialog = element('delete-dialog');
const historyList = element('history-list');
const incidentList = element('incident-list');
const historyStatus = element('history-status');
const mapStatus = element('map-status');
const workspaceTabs = Array.from(element('workspace-tabs').querySelectorAll('[role=tab]'));
const dates = new Intl.DateTimeFormat('fr-CH', {dateStyle: 'medium', timeStyle: 'short'});
const apiRoot = './api/v1/';
const outagePercent = new Intl.NumberFormat('fr-FR', {style: 'percent', maximumFractionDigits: 1});
const defaultCenter = [46.8, 8.2];
let map, tiles, detachRoute, locationMarkers, highlight, personalMap, membership, comparison, itineraries, portability;
let contributes = false;
let devices;
let tripFromItinerary = false;
let currentAccount, currentTrip, nextOffset, detailRequest;
let historyRequest = 0;
let savedMapView;
let mapMode = 'personal', communityAccess = false, communityViewRequest = 0;
const themedMarkers = new Map();
const registration = registrationViews.create({api, onError: showError});

function syncRegistrationAdmin() {
  registration.setAdminVisible(Boolean(currentAccount) && !element('settings').hidden &&
    !element('tab-settings-admin').hidden && !element('settings-admin').hidden);
  const personalSettings = !element('settings').hidden && !element('settings-personal').hidden;
  devices?.setVisible(personalSettings);
  membership?.setSettingsVisible(personalSettings);
}

async function api(path, {zip = false, ...options} = {}) {
  const headers = {'X-Network-Mapper-Web': '1'};
  if (typeof options.body === 'string') headers['Content-Type'] = 'application/json';
  if (options.body instanceof Blob) headers['Content-Type'] = 'application/zip';
  const response = await fetch(apiRoot + path, {...options, headers});
  if (response.ok && zip) return response.blob();
  if (response.status === 204) return null;
  const result = await response.json().catch(() => null);
  if (!response.ok) {
    const error = new Error(result?.error || 'Le serveur est temporairement indisponible.');
    error.status = response.status;
    error.code = result?.code;
    throw error;
  }
  return result;
}

function duration(ms) {
  const seconds = Math.round(ms / 1000);
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor(seconds % 3600 / 60);
  const rest = seconds % 60;
  if (ms > 0 && seconds === 0) return '< 1 s';
  return [hours && hours + ' h', minutes && minutes + ' min', (rest || !seconds) && rest + ' s'].filter(Boolean).join(' ');
}

function outageShare(trip) {
  if (!(trip.observedMs > 0)) return 'Temps sans Internet indisponible';
  const ratio = trip.outageMs / trip.observedMs;
  const share = ratio > 0 && ratio < .001 ? 'Moins de ' + outagePercent.format(.001) : outagePercent.format(ratio);
  return share + ' sans Internet · ' + duration(trip.observedMs) + ' observées';
}

function child(tag, text, className) {
  const node = document.createElement(tag);
  node.textContent = text;
  if (className) node.className = className;
  return node;
}

function initMap() {
  if (!map) {
    map = L.map('map', {preferCanvas: true, zoomAnimation: false, minZoom: 2, maxZoom: 19})
      .setView(defaultCenter, 7);
    L.control.scale({imperial: false}).addTo(map);
    map.on('resize', () => { if (tiles) tiles.options.keepBuffer = osmBuffer(); });
  }
  map.invalidateSize();
}

function osmBuffer() {
  const size = map.getSize();
  return Math.max(2, Math.min(5, Math.ceil(Math.max(size.x, size.y) / 256)));
}

function showTiles() {
  if (tiles) return;
  tiles = L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png', {
    maxZoom: 19,
    className: 'nm-osm-base',
    updateWhenIdle: true,
    updateWhenZooming: false,
    keepBuffer: osmBuffer(),
    referrerPolicy: 'strict-origin-when-cross-origin',
    attribution: '&copy; <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a> contributors',
  }).addTo(map);
}


function clearTrip() {
  portability?.setTrip(null);
  if (deleteDialog.open) deleteDialog.close();
  detailRequest?.abort();
  detailRequest = null;
  detachRoute?.();
  detachRoute = null;
  locationMarkers?.remove();
  locationMarkers = null;
  themedMarkers.clear();
  highlight = null;
  currentTrip = null;
  incidentList.replaceChildren();
  element('incident-status').textContent = '';
  element('trip-metrics').hidden = true;
  element('trip-caption').textContent = 'Sélectionnez un trajet pour l’afficher.';
  mapStatus.textContent = '';
}

function selectWorkspaceTab(tab, focus = false) {
  const showingTrips = tab.id === 'tab-trips';
  if (!showingTrips && !element('workspace').hidden && map) {
    savedMapView = {center: map.getCenter(), zoom: map.getZoom(), size: map.getSize()};
    suspendCommunity();
  }
  for (const candidate of workspaceTabs) {
    const selected = candidate === tab;
    candidate.setAttribute('aria-selected', String(selected));
    candidate.tabIndex = selected ? 0 : -1;
    element(candidate.getAttribute('aria-controls')).hidden = !selected;
  }
  if (showingTrips && savedMapView) {
    const view = savedMapView;
    savedMapView = null;
    const container = map.getContainer();
    if (container.clientWidth !== view.size.x || container.clientHeight !== view.size.y || !map.getSize().equals(view.size)) {
      map.invalidateSize({animate: false, pan: false});
    }
    if (!map.getCenter().equals(view.center) || map.getZoom() !== view.zoom) {
      map.setView(view.center, view.zoom, {animate: false, reset: true});
    }
  }
  personalMap?.setVisible(showingTrips && mapMode !== 'compare');
  comparison?.setVisible(showingTrips && mapMode === 'compare');
  itineraries?.setVisible(tab.id === 'tab-itineraries');
  membership?.refresh();
  syncRegistrationAdmin();
  if (focus) tab.focus();
}

for (const [index, tab] of workspaceTabs.entries()) {
  tab.addEventListener('click', () => selectWorkspaceTab(tab));
  tab.addEventListener('keydown', event => {
    let next;
    switch (event.key) {
      case 'ArrowLeft': next = (index + workspaceTabs.length - 1) % workspaceTabs.length; break;
      case 'ArrowRight': next = (index + 1) % workspaceTabs.length; break;
      case 'Home': next = 0; break;
      case 'End': next = workspaceTabs.length - 1; break;
      default: return;
    }
    event.preventDefault();
    selectWorkspaceTab(workspaceTabs[next], true);
  });
}

function showLogin(message = '') {
  mapPreferencesForm.reset();
  mapPreferencesStatus.textContent = '';
  devices?.dispose();
  devices = null;
  registration.setAccount(null);
  portability?.dispose();
  portability = null;
  contributes = false;
  itineraries?.dispose();
  itineraries = null;
  currentAccount = null;
  historyRequest++;
  communityViewRequest++;
  membership?.dispose();
  membership = null;
  comparison?.dispose();
  comparison = null;
  communityAccess = false;
  mapMode = 'personal';
  updateMapModeUI();
  personalMap?.dispose();
  personalMap = null;
  clearTrip();
  tiles?.remove();
  tiles = null;
  map?.setView(defaultCenter, 7, {animate: false});
  historyList.replaceChildren();
  tokenList.replaceChildren();
  clearNewToken();
  savedMapView = null;
  element('account-content').hidden = true;
  element('workspace-navigation').hidden = true;
  element('workspace').hidden = true;
  element('settings').hidden = true;
  element('account-bar').hidden = true;
  if (accountDialog.open) accountDialog.close();
  element('access').hidden = false;
  element('login-error').textContent = message;
  registration.showPublic();
}

function showAccount(account) {
  currentAccount = account;
  devices?.dispose();
  devices = deviceViews.create({api, onError:showError, formatDate: ms => dates.format(ms)});
  registration.setAccount(account);
  portability?.dispose();
  portability = portabilityViews.create({api, onError: showError, formatDate: ms => dates.format(ms),
    contributes: () => contributes, onChange: () => {
      personalMap?.invalidate();
      comparison?.refresh();
      itineraries?.refresh();
      membership?.refresh();
      if (currentTrip) loadTrip(currentTrip, tripFromItinerary);
      loadHistory(false);
    }});
  element('access').hidden = true;
  element('account-content').hidden = false;
  element('workspace-navigation').hidden = false;
  selectWorkspaceTab(workspaceTabs[0]);
  element('account-bar').hidden = false;
  element('account-name').textContent = account.username;
  document.querySelector('.avatar').textContent = account.username.slice(0, 2);
  initMap();
  map.setView(defaultCenter, 7, {animate: false});
  showTiles();
  personalMap?.dispose();
  personalMap = personalMaps.create({map, api, onError: showError, onCommunityDenied: denyCommunity,
    onScopeChanged: reloadAccountScope, formatDuration: duration});
  comparison?.dispose();
  comparison = comparisonMaps.create({map, api, onError: showError, onDenied: denyCommunity, formatDuration: duration});
  if (account.mapPreferences) {
    ++mapPreferencesDraft;
    applyMapPreferences(account.mapPreferences, true);
    mapPreferencesButton.disabled = false;
    mapPreferencesStatus.textContent = '';
  } else loadMapPreferences(account);
  itineraries?.dispose();
  itineraries = itineraryViews.create({api, onError: showError, openTrip: id => {
    selectWorkspaceTab(workspaceTabs[0]);
    loadTrip(id, true);
  }});
  membership?.dispose();
  membership = communitySettings.create({
    api,
    onSettings: applyCommunitySettings,
    onTabChange: syncRegistrationAdmin,
    onInvalidate: suspendCommunity,
    onUnauthorized: error => showError(error, mapStatus),
  });
  membership.refresh();
  personalMap.setVisible(true);
  showOverview();
  loadHistory(false);
}

function reloadAccountScope() {
  showLogin('Vérification du compte…');
  api('auth/me').then(account => {
    if (!currentAccount) showAccount(account);
  }).catch(error => {
    if (!currentAccount) showLogin(error.status === 401 ? 'Votre session a changé.' : error.message);
  });
}

const mapPreferencesForm = element('map-preferences-form');
const mapPreferencesButton = mapPreferencesForm.querySelector('button');
const mapPreferencesStatus = element('map-preferences-status');
let mapPreferencesDraft = 0;
mapPreferencesForm.addEventListener('change', () => { mapPreferencesDraft++; });
function applyMapPreferences(value, initial, fillForm = true) {
  document.documentElement.dataset.missingStyle = value.missingStyle;
  if (fillForm) {
    element('map-default-indicator').value = value.indicator;
    element('map-missing-style').value = value.missingStyle;
  }
  personalMap?.preferences(value, initial);
  comparison?.preferences(value);
}

async function loadMapPreferences(account) {
  const draft = ++mapPreferencesDraft;
  applyMapPreferences({indicator:'cumulative', missingStyle:'gray'}, true);
  mapPreferencesButton.disabled = true;
  mapPreferencesStatus.textContent = 'Chargement des préférences…';
  try {
    const value = await api('map/preferences');
    if (currentAccount !== account) return;
    applyMapPreferences(value, true, draft === mapPreferencesDraft);
    mapPreferencesStatus.textContent = draft === mapPreferencesDraft ? '' : 'Vos modifications sont prêtes à être enregistrées.';
  } catch (error) {
    if (currentAccount === account) showError(error, mapPreferencesStatus);
  } finally {
    if (currentAccount === account) mapPreferencesButton.disabled = false;
  }
}

mapPreferencesForm.addEventListener('submit', async event => {
  event.preventDefault();
  if (!currentAccount || mapPreferencesButton.disabled) return;
  const account = currentAccount;
  const draft = mapPreferencesDraft;
  mapPreferencesButton.disabled = true;
  mapPreferencesStatus.textContent = 'Enregistrement des préférences…';
  try {
    const value = await api('map/preferences', {method:'PUT', body:JSON.stringify({
      indicator:element('map-default-indicator').value,
      missingStyle:element('map-missing-style').value,
    })});
    if (account !== currentAccount) return;
    applyMapPreferences(value, false, draft === mapPreferencesDraft);
    mapPreferencesStatus.textContent = draft === mapPreferencesDraft ? 'Préférences enregistrées.'
      : 'Préférences enregistrées. Vos dernières modifications restent à enregistrer.';
  } catch (error) {
    if (account === currentAccount) showError(error, mapPreferencesStatus);
  } finally {
    if (account === currentAccount) mapPreferencesButton.disabled = false;
  }
});

function showError(error, target) {
  if (error.status === 401) showLogin('Votre session a expiré.');
  else target.textContent = error.message;
}

function updateMapModeUI() {
  const shared = mapMode === 'community';
  const comparing = mapMode === 'compare';
  element('map-modes').hidden = !currentAccount || Boolean(currentTrip);
  element('map-mode-community').hidden = !communityAccess;
  element('map-mode-personal').setAttribute('aria-pressed', String(mapMode === 'personal'));
  element('map-mode-community').setAttribute('aria-pressed', String(shared));
  element('map-mode-compare').setAttribute('aria-pressed', String(comparing));
  element('compare-controls').hidden = !comparing || Boolean(currentTrip);
  element('compare-legend').hidden = !comparing || Boolean(currentTrip);
  element('map-filters').hidden = comparing || Boolean(currentTrip);
  element('zone-legend').hidden = comparing || Boolean(currentTrip) || element('map-representation').value === 'traces';
  if (!currentTrip) {
    const title = comparing ? 'Comparaison de connectivité' : shared ? 'Carte Communauté' : 'Carte personnelle';
    element('map-title').textContent = title;
    element('map').setAttribute('aria-label', title);
    if (comparing) element('trip-caption').textContent = 'Écart de temps hors ligne dans les mêmes zones et chez les mêmes opérateurs';
  }
}

function useMapMode(next) {
  if (mapMode !== next) {
    if (mapMode === 'compare') comparison?.leave();
    mapMode = next;
    const workspaceVisible = !element('workspace').hidden;
    if (next === 'compare') {
      personalMap?.setVisible(false);
      comparison?.enter(workspaceVisible);
    } else {
      personalMap?.setMode(next);
      personalMap?.setVisible(workspaceVisible);
    }
  }
  updateMapModeUI();
}

function suspendCommunity() {
  communityViewRequest++;
  personalMap?.pauseCommunity(true);
  comparison?.pauseCommunity(true);
}

function applyCommunitySettings(settings) {
  contributes = Boolean(settings?.enabled);
  syncRegistrationAdmin();
  communityAccess = Boolean(settings?.access);
  comparison?.setCommunityAccess(communityAccess);
  if (!communityAccess && mapMode === 'community') useMapMode('personal');
  else if (communityAccess && !document.hidden && !element('workspace').hidden) {
    personalMap?.pauseCommunity(false);
    comparison?.pauseCommunity(false);
  }
  updateMapModeUI();
}

function denyCommunity() {
  suspendCommunity();
  applyCommunitySettings(null);
  membership?.refresh();
}

element('map-mode-personal').addEventListener('click', () => {
  communityViewRequest++;
  useMapMode('personal');
});
element('map-mode-compare').addEventListener('click', () => {
  communityViewRequest++;
  useMapMode('compare');
  membership?.refresh();
});
element('map-mode-community').addEventListener('click', async event => {
  if (!membership || !communityAccess || currentTrip || mapMode === 'community') return;
  const button = event.currentTarget;
  const request = ++communityViewRequest;
  button.disabled = true;
  try {
    const settings = await membership.refresh();
    if (request === communityViewRequest && settings?.access && !document.hidden && !element('workspace').hidden) {
      useMapMode('community');
    }
  } finally {
    button.disabled = false;
  }
});

document.addEventListener('visibilitychange', () => {
  if (document.hidden) suspendCommunity();
  else openMapConsultation();
});
window.addEventListener('pagehide', suspendCommunity);
window.addEventListener('pageshow', event => {
  if (event.persisted) openMapConsultation();
});

function openMapConsultation() {
  membership?.refresh();
  if (mapMode === 'personal') personalMap?.revalidate();
  if (mapMode === 'compare') comparison?.revalidate();
}

async function loadHistory(append) {
  const request = ++historyRequest;
  const offset = append ? nextOffset : 0;
  historyStatus.textContent = 'Chargement des trajets…';
  element('more-trips').disabled = true;
  try {
    const page = await api('trips?offset=' + offset);
    if (request !== historyRequest || !currentAccount) return;
    if (!append) historyList.replaceChildren();
    for (const trip of page.trips) {
      const item = child('li', '');
      const button = child('button', '', 'trip-button');
      button.type = 'button';
      button.dataset.trip = trip.uuid;
      if (trip.uuid === currentTrip) button.setAttribute('aria-current', 'true');
      const info = [trip.device, trip.status === 'interrupted' ? 'Interrompu' : 'Terminé'].filter(Boolean).join(' · ');
      button.append(child('strong', dates.format(trip.startedUtcMs)), child('span', info),
        child('span', outageShare(trip), trip.observedMs > 0 && trip.outageMs > 0 ? 'trip-issue' : ''));
      button.addEventListener('click', () => loadTrip(trip.uuid));
      item.append(button);
      historyList.append(item);
    }
    nextOffset = page.nextOffset;
    element('more-trips').hidden = nextOffset === null;
    historyStatus.textContent = historyList.children.length ? '' : 'Envoyez un trajet clôturé depuis Android pour le consulter ici.';
  } catch (error) {
    if (request === historyRequest) showError(error, historyStatus);
  } finally {
    if (request === historyRequest) element('more-trips').disabled = false;
  }
}

function showOverview(focus = false) {
  tripFromItinerary = false;
  clearTrip();
  for (const button of historyList.querySelectorAll('[aria-current]')) button.removeAttribute('aria-current');
  const title = element('map-title');
  element('trip-caption').textContent = 'Tous vos trajets';
  element('map-filters').hidden = false;
  element('zone-legend').hidden = false;
  element('trip-legend').hidden = true;
  element('back-to-map').hidden = true;
  personalMap?.leaveDetail();
  updateMapModeUI();
  if (focus) {
    title.tabIndex = -1;
    title.focus({preventScroll: true});
  }
}

async function loadTrip(id, fromItinerary = false) {
  personalMap?.enterDetail();
  clearTrip();
  currentTrip = id;
  tripFromItinerary = fromItinerary;
  communityViewRequest++;
  useMapMode('personal');
  element('map-title').textContent = 'Détail du trajet';
  element('trip-caption').textContent = '';
  element('map').setAttribute('aria-label', 'Carte interactive du trajet');
  element('map-filters').hidden = true;
  element('zone-legend').hidden = true;
  element('trip-legend').hidden = false;
  element('back-to-map').hidden = false;
  element('back-to-map').textContent = fromItinerary ? 'Retour à l’itinéraire' : 'Retour à la carte personnelle';
  const title = element('map-title');
  title.tabIndex = -1;
  title.focus({preventScroll: true});
  title.scrollIntoView({block: 'nearest'});
  for (const button of historyList.querySelectorAll('button')) {
    if (button.dataset.trip === id) button.setAttribute('aria-current', 'true');
    else button.removeAttribute('aria-current');
  }
  mapStatus.textContent = 'Chargement du trajet…';
  const request = new AbortController();
  detailRequest = request;
  try {
    const trip = await api('trips/' + encodeURIComponent(id), {signal: request.signal});
    if (detailRequest !== request || !currentAccount) return;
    showTrip(trip);
  } catch (error) {
    if (detailRequest === request && error.name !== 'AbortError') showError(error, mapStatus);
  }
}

element('back-to-map').addEventListener('click', () => {
  if (tripFromItinerary) {
    selectWorkspaceTab(element('tab-itineraries'), true);
    showOverview();
  } else showOverview(true);
});

function showTrip(trip) {
  portability?.setTrip(trip);
  const geometry = routeLayers.routeGeometry(trip);
  element('trip-caption').textContent = [dates.format(trip.startedUtcMs), trip.status === 'interrupted' ? 'Interrompu' : 'Terminé'].join(' · ');
  element('observed-duration').textContent = trip.observedMs > 0 ? duration(trip.observedMs) : 'Inconnue';
  element('outage-duration').textContent = trip.observedMs > 0 ? duration(trip.outageMs) : '—';
  element('outage-count').textContent = trip.observedMs > 0 ? trip.outageCount : '—';
  element('trip-metrics').hidden = false;
  mapStatus.textContent = geometry.positions.length ? '' : 'Aucune position GPS exploitable pour ce trajet.';
  if (!geometry.positions.length) map.setView(defaultCenter, 7);
  else {
    const bounds = L.latLngBounds(geometry.positions);
    map.fitBounds(bounds, {padding: [34, 34], maxZoom: 17, animate: false});
  }
  detachRoute = routeLayers.draw(map, geometry);
  locationMarkers = L.layerGroup().addTo(map);
  if (geometry.positions.length) {
    const first = geometry.positions[0];
    const last = geometry.positions.at(-1);
    themedMarker(first, {radius: 5, fillOpacity: 1, weight: 2}, '--first-marker')
      .bindTooltip('Première position').addTo(locationMarkers);
    if (last !== first && (last[0] !== first[0] || last[1] !== first[1])) {
      themedMarker(last, {radius: 5, fillOpacity: 1, weight: 2}, '--last-marker', '--last-ring')
        .bindTooltip('Dernière position').addTo(locationMarkers);
    }
  }
  element('incident-status').textContent = trip.observedMs === 0 ? 'Connectivité indéterminée.' :
    trip.outages.length === 0 ? 'Aucune coupure pendant la durée observée.' : '';
  for (const [index, span] of trip.outages.entries()) {
    const label = 'Coupure ' + (index + 1) + ' · ' + duration(span[1] - span[0]);
    const button = child('button', label);
    button.type = 'button';
    const marker = geometry.markers[index];
    const position = marker.start || marker.focus || marker.recovery;
    button.addEventListener('click', () => focusOutage(position, button));
    const item = child('li', '');
    item.append(button);
    incidentList.append(item);
    if (marker.start) {
      const title = 'Début de la coupure ' + (index + 1) + ' · ' + duration(span[0]);
      addIncidentMarker(marker.start, 8, '--outage', title, button);
    }
    if (marker.recovery) {
      const title = 'Connexion de nouveau constatée · ' + duration(marker.recoveryTime);
      addIncidentMarker(marker.recovery, 5, '--recovery', title, button);
    }
  }
}

function markerColors(palette, fill, ring) {
  const style = {color: palette.getPropertyValue(ring).trim()};
  if (fill) style.fillColor = palette.getPropertyValue(fill).trim();
  return style;
}

function themedMarker(position, options, fill, ring = '--marker-ring') {
  const palette = getComputedStyle(document.documentElement);
  const marker = L.circleMarker(position, {...options, ...markerColors(palette, fill, ring)});
  themedMarkers.set(marker, {fill, ring});
  return marker;
}

window.addEventListener('networkmapper-themechange', () => {
  const palette = getComputedStyle(document.documentElement);
  for (const [marker, colors] of themedMarkers) {
    marker.setStyle(markerColors(palette, colors.fill, colors.ring));
  }
});

function addIncidentMarker(position, radius, fill, title, button) {
  const marker = themedMarker(position, {radius, weight: 2, fillOpacity: 1}, fill)
    .bindTooltip(title).addTo(locationMarkers);
  marker.on('click', () => {
    focusOutage(position, button);
    marker.openTooltip();
  });
}

function focusOutage(position, button) {
  for (const candidate of incidentList.querySelectorAll('button')) candidate.removeAttribute('aria-current');
  button.setAttribute('aria-current', 'true');
  if (highlight) {
    themedMarkers.delete(highlight);
    locationMarkers.removeLayer(highlight);
  }
  highlight = null;
  element('incident-status').textContent = position ? '' : 'Aucune position GPS exploitable pendant cette coupure.';
  if (position) {
    map.setView(position, Math.max(map.getZoom(), 14), {animate: false});
    highlight = themedMarker(position, {radius: 12, weight: 2, fill: false, interactive: false}, null, '--incident-highlight')
      .addTo(locationMarkers);
  }
}

element('login-form').addEventListener('submit', async event => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button');
  element('login-error').textContent = '';
  button.disabled = true;
  try {
    const {username, password} = Object.fromEntries(new FormData(form));
    const account = await api('auth/login', {method: 'POST', body: JSON.stringify({username, password})});
    form.reset();
    showAccount(account);
  } catch (error) {
    element('login-error').textContent = error.message;
  } finally {
    button.disabled = false;
  }
});

element('delete-trip').addEventListener('click', () => {
  if (!currentAccount || !currentTrip) return;
  element('delete-error').textContent = '';
  deleteDialog.showModal();
});
element('confirm-delete-trip').addEventListener('click', async event => {
  if (!currentAccount || !currentTrip) return;
  const owner = currentAccount;
  const trip = currentTrip;
  const button = event.currentTarget;
  button.disabled = true;
  element('delete-error').textContent = '';
  try {
    await api('trips/' + encodeURIComponent(trip), {method: 'DELETE', body: JSON.stringify({confirm: true})});
    if (currentAccount !== owner) return;
    personalMap?.invalidate();
    comparison?.refresh();
    itineraries?.refresh();
    membership?.refresh();
    if (currentTrip === trip) showOverview();
    await loadHistory(false);
  } catch (error) {
    if (currentAccount === owner && currentTrip === trip && deleteDialog.open) {
      showError(error, element('delete-error'));
    }
  } finally {
    button.disabled = false;
  }
});

element('refresh-history').addEventListener('click', () => {
  personalMap?.invalidate();
  comparison?.refresh();
  loadHistory(false);
});
element('more-trips').addEventListener('click', () => loadHistory(true));

const tokenStatus = element('token-status');
const tokenList = element('token-list');
const tokenOutput = element('token-output');
const tokenPanel = element('new-token');

function clearNewToken() {
  tokenOutput.value = '';
  tokenPanel.hidden = true;
}
accountDialog.addEventListener('close', clearNewToken);
element('account-menu').addEventListener('click', () => {
  tokenStatus.textContent = '';
  loadTokens();
  accountDialog.showModal();
});

async function loadTokens() {
  const owner = currentAccount;
  try {
    const tokens = await api('auth/tokens');
    if (owner !== currentAccount) return;
    tokenList.replaceChildren();
    for (const token of tokens) {
      const item = child('li', token.label);
      const button = child('button', 'Révoquer', 'secondary');
      button.type = 'button';
      button.addEventListener('click', async () => {
        try {
          button.disabled = true;
          await api('auth/tokens/' + encodeURIComponent(token.id), {method: 'DELETE'});
          if (owner !== currentAccount) return;
          clearNewToken();
          await loadTokens();
        } catch (error) {
          button.disabled = false;
          if (owner === currentAccount) showError(error, tokenStatus);
        }
      });
      item.append(button);
      tokenList.append(item);
    }
  } catch (error) { if (owner === currentAccount) showError(error, tokenStatus); }
}

element('token-form').addEventListener('submit', async event => {
  event.preventDefault();
  const form = event.currentTarget;
  const button = form.querySelector('button');
  button.disabled = true;
  tokenStatus.textContent = '';
  const openingAccount = currentAccount;
  try {
    const {label} = Object.fromEntries(new FormData(form));
    const result = await api('auth/tokens', {method: 'POST', body: JSON.stringify({label})});
    if (openingAccount !== currentAccount) return;
    form.reset();
    if (accountDialog.open) {
      tokenOutput.value = result.token;
      tokenPanel.hidden = false;
    }
    await loadTokens();
  } catch (error) {
    if (openingAccount === currentAccount) showError(error, tokenStatus);
  } finally {
    button.disabled = false;
  }
});

element('copy-token').addEventListener('click', async () => {
  try {
    await navigator.clipboard.writeText(tokenOutput.value);
    tokenStatus.textContent = 'Jeton copié.';
  } catch {
    tokenOutput.select();
    tokenStatus.textContent = 'Sélectionnez le jeton pour le copier.';
  }
});

element('logout').addEventListener('click', async () => {
  try {
    await api('auth/logout', {method: 'POST'});
    showLogin();
  } catch (error) { showError(error, tokenStatus); }
});

api('auth/me').then(showAccount).catch(error => showLogin(error.status === 401 ? '' : error.message));






