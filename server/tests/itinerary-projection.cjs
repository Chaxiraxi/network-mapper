'use strict';

// No network, browser, credentials or user data. Recover each point's expected
// position from the slippy-map tile URL and its placement, without using the
// application's projection to determine the reference Mercator latitude.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const vm = require('node:vm');
const source = fs.readFileSync(path.join(__dirname, '../app/web/itinerary-tiles.js'), 'utf8');
const project = vm.runInNewContext(source + '\nitineraryTiles.project', {}, {timeout: 1000});
const maxLatitude = Math.atan(Math.sinh(Math.PI)) * 180 / Math.PI;
const tolerance = 1e-5;
let checked = 0, maxError = 0, maxTiles = 0;

function parseTile(tile) {
  const match = tile.url.match(/^https:\/\/tile\.openstreetmap\.org\/(\d+)\/(\d+)\/(\d+)\.png$/);
  assert.ok(match, 'Expected a canonical tile URL without extra parameters');
  const [z, column, row] = match.slice(1).map(Number);
  const n = 2 ** z;
  assert.ok(z <= 19 && column < n && row < n && tile.size > 0);
  assert.ok(tile.x < 640 && tile.x + tile.size > 0 && tile.y < 220 && tile.y + tile.size > 0);
  return {...tile, n, column, row};
}

function verify(paths, compact) {
  const {tracks, tiles, ox, oy, scale} = project(paths, compact);
  const parsed = tiles.map(parseTile);
  assert.equal(tracks.length, paths.length);
  assert.ok(parsed.length > 0 && parsed.length <= 8, 'Unbounded tile count');
  maxTiles = Math.max(maxTiles, tiles.length);
  tracks.forEach((track, index) => {
    assert.equal(track.direction, paths[index].direction);
    assert.equal(track.points.length, paths[index].coordinates.length);
    track.points.forEach(([nx, ny], i) => {
      const [lat, lon] = paths[index].coordinates[i];
      const x = nx * scale + ox, y = ny * scale + oy;
      assert.ok(x >= 10 && x <= 630 && y >= 10 && y <= 210, 'Line outside preview');
      if (i) assert.ok(Math.abs(nx - track.points[i - 1][0]) <= 0.5, 'Long way around the world');
      const tile = parsed.find(t => x >= t.x - tolerance && x < t.x + t.size + tolerance &&
        y >= t.y - tolerance && y < t.y + t.size + tolerance);
      assert.ok(tile, 'No tile underneath a projected point');
      const {n, column, row, size} = tile;
      const latitude = Math.max(-maxLatitude, Math.min(maxLatitude, lat));
      const mercator = Math.log(Math.tan((90 + latitude) * Math.PI / 360));
      const xRef = tile.x + size * ((lon + 180) / 360 * n - column);
      const yRef = tile.y + size * ((1 - mercator / Math.PI) * n / 2 - row);
      const dx = xRef - x;
      const wrapped = dx - Math.round(dx / (size * n)) * (size * n);
      const error = Math.max(Math.abs(wrapped), Math.abs(yRef - y));
      assert.ok(error < tolerance, 'Tile and path disagree by ' + error + ' pixels');
      maxError = Math.max(error, maxError);
      checked++;
    });
  });
}

assert.equal(project([]), null);
assert.equal(project([{coordinates: [[NaN, 0], [0, Infinity]]}]), null);
const extremes = [
  [[0, 0], [0, 0]], [[90, 180], [-90, -180]], [[0, -180], [0, 180]],
  [[46, 179.98], [46, -179.98]], [[0, -45], [0, 45]],
  [[-85.051, -178], [-85.05, -179]], [[85, 1], [85, 1.000001]],
  [[-46, 180], [-46, -179.9999], [-46, 179.9999]],
];
let seed = 0x6d60a5;
function random() {
  seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
  return seed / 4294967296;
}
function route(k) {
  if (k < extremes.length) return extremes[k];
  const lat = 168 * random() - 84;
  const lon = k % 3 ? 360 * random() - 180 : 180;
  const span = 10 ** (random() * 7 - 5);
  return Array.from({length: 18}, (_, j) => {
    const y = lat + Math.sin(j) * Math.min(0.75, span / 10);
    const x = lon + span * (j / 17 - 0.5);
    return [y, (x + 540) % 360 - 180];
  });
}
for (let k = 0; k < 1000; k++) {
  const coordinates = route(k);
  const paths = [{direction: 'forward', coordinates},
    {direction: 'reverse', coordinates: [...coordinates].reverse()}];
  for (const compact of [true, false]) verify(paths, compact);
}
console.log('PASS 1,000 preview scenarios, points=' + checked + ', max tiles=' + maxTiles +
  ', maximum projection error=' + maxError + ' px');
