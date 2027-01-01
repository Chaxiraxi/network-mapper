'use strict';

// The fixture serves the real page and scripts. The browser gets synthetic
// measures and local PNGs only. Even an HTTP cache miss never reaches OSM.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {spawn} = require('node:child_process');
const {createHash} = require('node:crypto');
const web = path.resolve(__dirname, '../app/web');
const browser = process.env.BROWSER_PATH || path.join(process.env.LOCALAPPDATA || '',
  'BraveSoftware/Brave-Browser/Application/brave.exe');
const pixel = 'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+/aZkAAAAASUVORK5CYII=';
const pause = ms => new Promise(resolve => setTimeout(resolve, ms));
async function until(predicate, label) {
  for (const stop = Date.now() + 12000; Date.now() < stop; ) {
    const result = await predicate();
    if (result) return result;
    await pause(40);
  }
  throw Error(label);
}

let revision = 1;
const cacheScope = 'fixture';
let sources = [];
const queries = [], images = [];
const diagonal = process.env.NM_PATHBOX_ROUNDING === '1'
  ? require('./map-path-bands-rounding.cjs')()
  : process.env.NM_PAN_DIAGONAL === '1' && require('./map-pan-diagonal.cjs')();
function payload(params) {
  if (diagonal) {
    const answer = diagonal.response(params);
    if (answer) return {...answer, revision, cacheScope};
  }
  const grid = params.get('grid');
  const resolution = Number(params.get('resolution'));
  const [west, south, east, north] = params.get('bbox').split(',').map(Number);
  const known = new Set(params.getAll('known'));
  const cells = sources.filter(({bounds: [w,s,e,n]}) => e > west && w < east && n > south && s < north);
  const tiles = cells.map(({id,bounds,ring,index}) => {
    const tile = {id:'12/' + (2000 + index) + '/1350'};
    const hex = grid === 'hex';
    const input = {pieces:[['trip','phone',10000,11000,1000,index === 2 ? 1 : 0]],incidents:[]};
    const entry = {id:(hex ? 'h/' : '') + id, bounds, input};
    if (hex) entry.geometry = [ring];
    tile.key = createHash('sha256').update(JSON.stringify([revision,entry])).digest('base64url');
    if (!known.has(tile.id + '.' + tile.key)) tile.cells = [entry];
    return tile;
  });
  const paths = params.has('paths') ? [{uuid:'trip', segments:[{state:'observed',
    coordinates:[[46.8,west],[46.8,east]]}]}] : [];
  queries.push({grid, resolution, hits:tiles.filter(t => !t.cells).length, sent:tiles.filter(t => t.cells).length});
  return {version:1, revision, cacheScope, indexing:false, grid, resolution, compute:'client', inputVersion:1,
    transportVersion:1, extent:null, tiles, paths, pathsTruncated:false};
}

const server = http.createServer(async (req,res) => {
  const url = new URL(req.url,'http://fixture');
  const send = data => res.writeHead(200,{'Content-Type':'application/json'}).end(JSON.stringify(data));
  switch (url.pathname) {
    case '/api/v1/auth/me':
      return send({accountId:'demo',username:'demo',mapPreferences:{indicator:'cumulative',missingStyle:'gray'}});
    case '/api/v1/trips': return send({trips:[],nextOffset:null});
    case '/api/v1/community/settings':
      return send({enabled:false,access:false,thresholds:{operator:1,operatorPeriod:1,unfiltered:1,period:1}});
    case '/api/v1/map/filters': return send({devices:[],operators:[],indexing:false});
    case '/api/v1/map/version': return send({revision,cacheScope,indexing:false});
    case '/api/v1/map': {
      const answer=payload(url.searchParams);
      if (diagonal) await diagonal.allowReply();
      if (answer.fixtureStatus) return res.writeHead(answer.fixtureStatus,{'Content-Type':'application/json'}).end(JSON.stringify({error:answer.error}));
      return send(answer);
    }
  }
  const file = url.pathname === '/' ? 'index.html' : url.pathname.startsWith('/assets/') ? url.pathname.slice(8) : '';
  if (!/^[A-Za-z0-9._-]+\.(js|css|html)$/.test(file)) return res.writeHead(404).end();
  try {
    const content = await fs.readFile(path.join(web,file));
    const type = {'.html':'text/html','.css':'text/css','.js':'text/javascript'}[path.extname(file)];
    res.writeHead(200,{'Content-Type':type}).end(content);
  } catch { res.writeHead(404).end(); }
});

(async () => {
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
  const profile = await fs.mkdtemp(path.join(os.tmpdir(),'nm-pan-'));
  const rendering = diagonal && process.env.NM_PAN_WEBGL === '1'
    ? ['--use-angle=swiftshader','--enable-unsafe-swiftshader'] : ['--disable-webgl'];
  const proc = spawn(browser,['--headless=new',...rendering,'--no-first-run','--disable-background-networking',
    '--remote-debugging-port=0','--user-data-dir=' + profile,'about:blank'],{stdio:'ignore',windowsHide:true});
  let socket;
  try {
    const port = await until(async () => (await fs.readFile(path.join(profile,'DevToolsActivePort'),'utf8')
      .catch(() => '')).split('\n')[0],'browser');
    const target = await until(async () => (await (await fetch('http://127.0.0.1:' + port + '/json/list'))
      .json()).find(x => x.type === 'page'),'page');
    socket = new WebSocket(target.webSocketDebuggerUrl);
    const pending = new Map(), errors = [];
    let serial = 0;
    const cdp = (method,params={}) => new Promise((resolve,reject) => {
      const id = ++serial;
      pending.set(id,{resolve,reject});
      socket.send(JSON.stringify({method,id,params}));
    });
    socket.addEventListener('message', event => {
      const message = JSON.parse(event.data);
      const {id,method,params} = message;
      if (method === 'Runtime.exceptionThrown') errors.push(params.exceptionDetails.exception?.description);
      if (method === 'Fetch.requestPaused') {
        images.push(params.request.url);
        cdp('Fetch.fulfillRequest',{requestId:params.requestId,responseCode:200,body:pixel,
          responseHeaders:[{name:'Content-Type',value:'image/png'},{name:'Cache-Control',value:'no-store'}]})
          .catch(e => errors.push(e.message));
      }
      if (!id) return;
      const {resolve,reject} = pending.get(id);
      pending.delete(id);
      if (message.error) reject(Error(message.error.message));
      else resolve(message.result);
    });
    await new Promise(resolve => socket.addEventListener('open',resolve,{once:true}));
    const ev = async expression => {
      const r = await cdp('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});
      if (r.exceptionDetails) throw Error(r.exceptionDetails.exception?.description || r.exceptionDetails.text);
      return r.result.value;
    };
    await cdp('Page.enable');
    await cdp('Runtime.enable');
    await cdp('Fetch.enable',{patterns:[{urlPattern:'https://*'}]});
    await cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:900,deviceScaleFactor:1,mobile:false});
    await cdp('Page.addScriptToEvaluateOnNewDocument',{source:
      'window.batches=[]; const originalSend=Worker.prototype.postMessage;' +
      'Worker.prototype.postMessage=function(m,...rest){' +
      ' if(m.kind==="zone") batches.push(m.value.map(c=>c.id)); return originalSend.call(this,m,...rest); };'});
    await cdp('Page.navigate',{url:'http://127.0.0.1:' + server.address().port});
    const settle = () => until(() => ev(`(() => {
      const workspace = document.querySelector('#workspace');
      if (!workspace || workspace.hidden || typeof map === 'undefined' || !map
          || typeof tiles === 'undefined' || !tiles) return false;
      const status = document.querySelector('#map-status');
      if (!status || status.dataset.preview === 'true' || tiles.isLoading()) return false;
      const text = status.textContent;
      if (/^Aucune (zone mesurée|mesure géolocalisée) /.test(text)) return true;
      if (document.querySelector('#map-representation').value === 'traces') {
        return text.startsWith('Tracés personnels') || text === 'Aucun tracé dans cette vue.';
      }
      return / zone[s]? visible[s]? · Maille/.test(text) && !document.querySelector('#zone-select').disabled;
    })()`), 'map rendered');
    await until(() => queries.length,'first viewport');
    await settle();
    if (diagonal) return await diagonal.run({cdp,ev,pause,until,settle,images,errors});
    const width = await ev('map.getSize().x');
    assert.ok(width >= 800, 'fixture expects the desktop map');
    // Both A and B contain the central cell. C, halfway back, needs the
    // left and right cells from both views. None of A/B contains C alone.
    const dx = 2 * Math.round(width * .38);
    const visible = () => ev("Array.from(document.querySelector('#zone-select').options,o=>o.value).filter(Boolean).sort()");
    const pan = async (x,y) => {
      await ev('map.panBy([' + x + ',' + y + '],{animate:false});true');
      await settle();
    };
    const counts = async () => ({api:queries.length,images:images.length,
      cells:await ev('batches.flat().length'),jobs:await ev('batches.length')});
    for (const [index,mode] of ['square','hex','heat'].entries()) {
      const z = 11 + index, step = dx / 2;
      sources = await ev(`(() => {
        const z = ${z}, origin = map.project([46.8,8.1], z);
        return [-.05,.38,.81].map((ratio,index) => {
          const x = Math.floor((origin.x + ratio * ${width}) / 32), y = Math.floor(origin.y/32);
          const p = (u,v) => {
            const a = map.unproject([(x+u)*32,(y+v)*32],z);
            return [a.lng,a.lat];
          };
          const ring = [p(.5,0),p(1,.25),p(1,.75),p(.5,1),p(0,.75),p(0,.25)];
          return {index,id:[z+3,x,y].join('/'),bounds:[...p(0,1),...p(1,0)],ring};
        });
      })()`);
      const labels = (...ids) => ids.map(i => (mode === 'hex' ? 'h/' : '') + sources[i].id).sort();
      await ev(`{
        const s=document.getElementById('map-representation');
        s.value='${mode}';
        s.dispatchEvent(new Event('change',{bubbles:true}));
        map.setView([46.8,8.1],${z},{animate:false,reset:true});
        true;
      }`);
      await settle();
      assert.deepEqual(await visible(), labels(0,1), mode + ' A');
      const a = await counts();
      await pan(dx,0);
      assert.deepEqual(await visible(), labels(1,2), mode + ' B');
      const b = await counts();
      assert.equal(b.api - a.api, 1, mode + ' new strip');
      assert.ok(b.images > a.images, mode + ' new basemap imagery');
      assert.equal(queries.at(-1).hits, 1, mode + ' confirmed middle fragment');
      assert.equal(queries.at(-1).sent, 1, mode + ' new fragment');
      assert.equal(b.cells - a.cells, 1, mode + ' compute only new fragment');
      await pan(-step,0);
      const c = await counts();
      assert.deepEqual(await visible(), labels(0,1,2), mode + ' C needs both rectangles');
      assert.deepEqual(c, b, mode + ' partial return');
      const painted = await ev(`(() => {
        const c=map.getPane('tripRoutes').querySelector('canvas');
        const r=c.getBoundingClientRect(), m=map.getContainer().getBoundingClientRect();
        const y=map.latLngToContainerPoint([46.8,8.1]).y;
        const pixels=c.getContext('2d').getImageData(Math.round(m.x-r.x)+6,Math.round(m.y-r.y+y)-3,${width}-12,7);
        return Array.from({length:pixels.width},(_,x)=>Array.from({length:7},(_,i)=>
          pixels.data[4*(i*pixels.width+x)+3]).some(Boolean)).filter(Boolean).length;
      })()`);
      assert.ok(painted >= width-16, mode + ' continuous path on union ' + painted + '/' + width);
      await pan(-dx+step,0);
      assert.deepEqual(await visible(), labels(0,1), mode + ' exact return to A');
      assert.deepEqual(await counts(), b, mode + ' exact return');
      // A diagonal movement reveals a previously unseen horizontal strip.
      // Cached corners alone are not proof of coverage.
      await pan(dx,195);
      const diagonal = await counts();
      assert.equal(diagonal.api, b.api + 1, mode + ' missing vertical coverage');
      await pan(-step,-89);
      assert.equal((await counts()).api, diagonal.api + 1, mode + ' gap inside envelope');
      console.log(mode, 'pan: one new tile, one computed cell. Partial and full returns:',
        c.api-b.api,'API calls,',c.images-b.images,'OSM requests,',c.jobs-b.jobs,'Worker jobs. Path OK.');
    }

    await ev("document.querySelector('#map-show-paths').click()");
    await settle();
    await pan(0,1700);
    assert.deepEqual(await visible(), []);
    await pan(dx,0);
    const empty = await counts();
    await pan(-dx/2,0);
    assert.deepEqual(await visible(), []);
    assert.deepEqual(await counts(), empty, 'empty coverage must also count');
    const previous = queries.length;
    await ev("document.querySelector('#tab-settings').click()");
    revision++;
    await ev("document.querySelector('#tab-trips').click()");
    await settle();
    assert.equal(queries.length,previous+1,'same extent, changed revision');
    assert.ok(images.length && images.every(s => /^https:\/\/tile\.openstreetmap\.org\/\d+\/\d+\/\d+\.png$/.test(s)));
    assert.deepEqual(errors,[]);
    console.log('PASS: gaps, empty regions and revision changes');
  } finally {
    socket?.close();
    proc.kill();
    server.closeAllConnections();
    server.close();
    await pause(350);
    await fs.rm(profile,{recursive:true,force:true,maxRetries:6,retryDelay:300});
  }
})().catch(error => {console.error(error.stack);process.exitCode=1;});
