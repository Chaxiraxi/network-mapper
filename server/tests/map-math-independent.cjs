'use strict';

// Fictional data only. Expected values below are calculated independently of
// the implementation and deliberately include unassigned and repeated trips.
const assert = require('node:assert/strict');
const math = require('../app/web/map-math.js');
const near = (actual, expected, label, epsilon = 1e-8) => {
  assert.ok(Number.isFinite(actual) && Math.abs(actual - expected) <= epsilon,
    `${label}: got ${actual}, expected ${expected}`);
};

const input = {
  quality: true,
  incidentsComplete: true,
  pieces: [
    ['trip-a1', 'device-a', 0, 10000, 10000, 1],
    ['trip-a2', 'device-a', 10000, 100000, 90000, 0],
    ['trip-b', 'device-b', 0, 3600000, 3600000, 0],
    ['trip-unknown', null, 0, 20000, 20000, 1],
  ],
  // Two overlapping representations of the same physical outage.
  incidents: [['trip-a1', 0, 0, 6000], ['trip-a1', 0, 4000, 10000],
    ['trip-unknown', 0, 0, 20000]],
  labels: [['device-a', 'A'], ['device-b', 'B']],
  metrics: [
    ['device-a', true, 50000, 1000, 10000, 1000, 300, 10, null, null],
    ['device-b', true, 50000, 1000, 10000, 1000, 300, 10, null, null],
  ],
};
const result = math.zone({id:'synthetic', input});
assert.equal(result.id, 'synthetic');
assert.equal(result.observedMs, 3720000);
assert.equal(result.outageMs, 30000);
assert.equal(result.devices, 2);
assert.equal(result.trips, 4);
assert.equal(result.affectedTrips, 2);
near(result.rate, .05, 'equal-device cumulative rate');
near(result.meanTripRate, .25, 'equal-device mean trip rate');
assert.equal(result.chart.incidentCount, 2);
assert.deepEqual(result.chart.incidentDurations, [10000, 20000]);
const a = result.byDevice.find(item => item.id === 'device-a');
const missing = result.byDevice.find(item => item.id === null);
near(a.rate, .1, 'device rate');
near(a.meanTripRate, .5, 'device mean trip rate');
near(a.quality.stabilityScore, 100 / 7, '36 outages/h stability');
near(a.quality.score, .9 * (80 + 20 / 7), 'device score');
assert.equal(missing.rate, null);
assert.equal(missing.meanTripRate, null);
assert.equal(missing.quality, undefined);

// Fractional portions are kept until final display rounding.
const fractional = math.zone({quality:false, incidentsComplete:true, incidents:[], pieces:[
  ['p', 'a', 0, 1000, 333.25, 1], ['p', 'a', 0, 1000, 666.75, 0],
]});
near(fractional.rate, .33325, 'fractional duration');
assert.equal(fractional.observedMs, 1000);

const empty = math.zone({quality:true, incidentsComplete:true, pieces:[], incidents:[], metrics:[]});
assert.equal(empty.rate, null);
assert.equal(empty.meanTripRate, null);
assert.equal(empty.devices, 0);
assert.equal(empty.quality, undefined);

const sixPerHour = math.quality({availability:1, observedMs:600000, outageCount:1,
  downloadMbps:50, uploadMbps:10, idleLatencyMs:30});
near(sixPerHour.stabilityScore, 50, 'six outages per hour');
near(sixPerHour.score, 90, 'score at six per hour');
const tooShort = math.quality({availability:1, observedMs:59999, outageCount:1,
  downloadMbps:null, uploadMbps:null, idleLatencyMs:null});
assert.equal(tooShort.stabilityScore, null);
assert.equal(tooShort.availabilityOnly, true);
assert.equal(tooShort.partial, true);
near(tooShort.score, 100, 'availability-only score');
const allOffline = math.quality({availability:0, observedMs:60000, outageCount:1,
  downloadMbps:null, uploadMbps:null, idleLatencyMs:null});
assert.equal(allOffline.score, 0);

const estimated = math.zone({quality:true, incidentsComplete:false,
  pieces:[['e','a',0,60000,60000,0]], incidents:[],
  metrics:[['a',false,0,0,0,0,0,0,25,null]], labels:[]});
assert.equal(estimated.quality.estimatedDownload, true);
assert.equal(estimated.quality.estimatedUpload, false);
assert.equal(estimated.quality.idleLatencyMs, null);
assert.equal(estimated.quality.outageCount, null);
assert.equal(estimated.chart.incidentCount, null);

const reference = math.comparison({comparisonInput:{comparableMs:2400000,comparableOutageMs:300000}, referenceRate:.065});
near(reference.expectedOutageMs,156000,'expected outage');
near(reference.excessOutageMs,144000,'signed excess');
near(reference.excessPoints,6,'percentage points');
near(reference.excessMinutesPerHour,3.6,'minutes per hour');
const absent = math.comparison({comparisonInput:{comparableMs:0,comparableOutageMs:0},referenceRate:null,excessOutageMs:null});
assert.equal(absent.excessOutageMs,null);
assert.throws(()=>math.zone({pieces:[]}),/Entrées cartographiques/);
console.log('PASS independent map arithmetic, privacy-safe grouping, absence and comparison.');
