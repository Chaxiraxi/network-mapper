'use strict';

const NetworkMapMath = (() => {
  const finite = Number.isFinite;
  const mean = values => {
    const samples = values.filter(finite);
    return samples.length ? samples.reduce((total, value) => total + value, 0) / samples.length : null;
  };

  function quality({availability, downloadMbps, uploadMbps, idleLatencyMs, outageCount, observedMs,
    estimatedDownload = false, estimatedUpload = false}) {
    const speed = (value, target) => finite(value) && value >= 0 ? Math.min(100, 100 * Math.log1p(value) / Math.log1p(target)) : null;
    const throughputScore = mean([speed(downloadMbps, 50), speed(uploadMbps, 10)]);
    const latencyScore = finite(idleLatencyMs) && idleLatencyMs >= 0
      ? Math.max(0, 100 * (1 - Math.log(Math.max(30, idleLatencyMs) / 30) / Math.log(10))) : null;
    const stabilityScore = finite(outageCount) && observedMs >= 60000
      ? 100 / (1 + outageCount * 3600000 / observedMs / 6) : null;
    const terms = [[throughputScore, 50], [latencyScore, 30], [stabilityScore, 20]].filter(([value]) => finite(value));
    const weights = terms.reduce((sum, [, weight]) => sum + weight, 0);
    const score = finite(availability) ? availability * (weights
      ? terms.reduce((sum, [value, weight]) => sum + value * weight, 0) / weights : 100) : null;
    return {score, availability, throughputScore, latencyScore, stabilityScore, outageCount,
      downloadMbps, uploadMbps, idleLatencyMs, estimatedDownload, estimatedUpload, estimated: estimatedDownload || estimatedUpload,
      availabilityOnly: !weights,
      partial: !finite(downloadMbps) || !finite(uploadMbps) || latencyScore === null || stabilityScore === null};
  }

  function comparison(source) {
    const {referenceRate} = source;
    const {comparableMs, comparableOutageMs} = source.comparisonInput || {};
    if (!(comparableMs > 0) || !finite(comparableOutageMs) || !finite(referenceRate)
        || referenceRate < 0 || referenceRate > 1) return source;
    const expectedOutageMs = comparableMs * referenceRate;
    const difference = comparableOutageMs - expectedOutageMs;
    const excessOutageMs = Math.abs(difference) < 1e-7 ? 0 : difference;
    return {...source, expectedOutageMs, excessOutageMs, excessPoints: 100 * excessOutageMs / comparableMs,
      excessMinutesPerHour: 60 * excessOutageMs / comparableMs};
  }

  function tally(table, key, duration, outage) {
    if (!table.has(key)) table.set(key, {observedMs:0, outageMs:0});
    const totals = table.get(key);
    totals.observedMs += duration;
    if (outage) totals.outageMs += duration;
    return totals;
  }

  function summarizeTrips(trips) {
    return {trips:trips.size, affectedTrips:Array.from(trips.values()).filter(trip => trip.outageMs > 0).length,
      meanTripRate:mean(Array.from(trips.values(), trip => trip.outageMs / trip.observedMs))};
  }

  function zone(payload) {
    const {input, ...geometry} = payload.input ? payload : {input:payload};
    if (!Array.isArray(input?.pieces) || !Array.isArray(input.incidents)) throw new Error('Entrées cartographiques indisponibles.');
    const trips = new Map(), devices = new Map(), tripDevices = new Map(), incidents = new Map();
    const labels = new Map(input.labels || []);
    let observedMs = 0, outageMs = 0;
    for (const [trip, device, startMs, , durationMs, outage] of input.pieces) {
      if (!(durationMs > 0) || !finite(durationMs)) continue;
      const totals = tally(trips, trip, durationMs, outage);
      if (finite(startMs) && startMs >= 0 && startMs <= 8640000000000000
          && (totals.passageMs === undefined || startMs < totals.passageMs)) totals.passageMs = startMs;
      const dev = tally(devices, device, durationMs, outage);
      dev.trips ??= new Map();
      tally(dev.trips, trip, durationMs, outage);
      tripDevices.set(trip, device);
      observedMs += durationMs;
      if (outage) outageMs += durationMs;
    }
    for (const [trip,start,lo,hi] of input.incidents) {
      if (!trips.has(trip) || !(hi > lo)) continue;
      const key = trip + '|' + start;
      if (!incidents.has(key)) incidents.set(key, {device:tripDevices.get(trip), spans:[]});
      incidents.get(key).spans.push([lo, hi]);
    }
    const incidentCounts = new Map();
    const durations = [];
    for (const {device, spans} of incidents.values()) {
      incidentCounts.set(device, (incidentCounts.get(device) || 0) + 1);
      spans.sort((a,b) => a[0] - b[0]);
      let previous = -Infinity;
      let duration = 0;
      for (const [lo, hi] of spans) {
        if (hi > previous) duration += hi - Math.max(lo, previous);
        previous = Math.max(previous, hi);
      }
      durations.push(duration);
    }
    const measurements = new Map((input.metrics || []).map(row => [row[0],row]));
    const byDevice = Array.from(devices, ([id, totals]) => {
      const rate = totals.outageMs / totals.observedMs;
      const facts = measurements.get(id);
      const outcome = {id, label:labels.get(id) || (id === null ? 'Trajets non attribués' : 'Appareil'),
        rate:id === null ? null : rate, observedMs:Math.round(totals.observedMs), outageMs:Math.round(totals.outageMs), ...summarizeTrips(totals.trips)};
      if (id === null) outcome.meanTripRate = null;
      if (id !== null && facts && input.quality === true) {
        const [,complete,dl,dlWeight,ul,ulWeight,rtt,rttCount,estDL,estUL] = facts;
        const estimatedDownload = !dlWeight && finite(estDL) && rate < 1;
        const estimatedUpload = !ulWeight && finite(estUL) && rate < 1;
        outcome.quality = quality({availability:1-rate, observedMs:totals.observedMs,
          downloadMbps:dlWeight > 0 ? dl / dlWeight : estimatedDownload ? estDL : null,
          uploadMbps:ulWeight > 0 ? ul / ulWeight : estimatedUpload ? estUL : null,
          idleLatencyMs:rttCount > 0 ? rtt / rttCount : null,
          outageCount:complete ? incidentCounts.get(id) || 0 : null, estimatedDownload, estimatedUpload});
      }
      return outcome;
    });
    const known = byDevice.filter(item => item.id !== null);
    const scores = known.flatMap(item => item.quality ? [item.quality] : []);
    const result = {...geometry, observedMs:Math.round(observedMs), outageMs:Math.round(outageMs), ...summarizeTrips(trips), devices:known.length,
      rate:mean(known.map(item => item.rate)), meanTripRate:mean(known.map(item => item.meanTripRate)), byDevice,
      chart:{incidentCount:input.incidentsComplete === false ? null : incidents.size,
        incidentDurations:input.incidentsComplete === false ? [] : durations.sort((a,b) => a-b),
        totalTrips:trips.size, trips:Array.from(trips, ([id, totals]) => ({
          ...totals, deviceLabel:labels.get(tripDevices.get(id)) || null,
        })).sort((first, second) => (second.passageMs ?? -1) - (first.passageMs ?? -1))}};
    if (scores.length) {
      result.quality = {};
      for (const key of ['score','availability','throughputScore','latencyScore','stabilityScore','downloadMbps','uploadMbps','idleLatencyMs']) {
        result.quality[key] = mean(scores.map(score => score[key]));
      }
      for (const key of ['partial','estimated','estimatedDownload','estimatedUpload']) result.quality[key] = scores.some(score => score[key]);
      result.quality.availabilityOnly = scores.every(score => score.availabilityOnly);
      result.quality.outageCount = scores.every(score => finite(score.outageCount))
        ? scores.reduce((sum, score) => sum + score.outageCount, 0) : null;
    }
    return result;
  }

  function batch(kind, value) {
    if (kind === 'zone') return value.map(zone);
    if (kind === 'comparison') return {...value, summary:comparison(value.summary), cells:value.cells.map(comparison)};
    throw new Error('Calcul cartographique inconnu.');
  }
  return {quality, comparison, zone, batch};
})();

if (typeof module !== 'undefined') module.exports = NetworkMapMath;
