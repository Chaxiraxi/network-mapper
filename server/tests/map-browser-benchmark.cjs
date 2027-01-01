// Reproducible synthetic NUC benchmark. No real account or external map tiles.
// Set NM_BENCH_URL, NM_BENCH_CREDENTIALS (JSON path), NM_BENCH_OUTPUT and BROWSER_PATH.
const fs = require('node:fs/promises');
const os = require('node:os');
const path = require('node:path');
const {spawn} = require('node:child_process');
const assert = require('node:assert/strict');
const url = process.env.NM_BENCH_URL;
const credentialsPath = process.env.NM_BENCH_CREDENTIALS;
const outputPath = process.env.NM_BENCH_OUTPUT;
const browserPath = process.env.BROWSER_PATH;
const representation = process.env.NM_BENCH_REPRESENTATION || 'square';
function verifyNavigation(result) {
  const {pan2s, return: back, zoom, palette} = result.stages;
  assert.equal(pan2s.apiRequests, 1, 'One map request after the continuous pan');
  assert.equal(zoom.apiRequests, 1, 'One map request after a change in resolution');
  assert.equal(back.apiRequests, 0, 'Restoring the same private viewport must reuse its measurements');
  assert.equal(back.transferredBytes, 0, 'A cached return must not download the route again');
  assert.equal(palette.apiRequests, 0, 'The alternative rate is already available');
  if (result.stages.partialReturn) {
    assert.equal(result.stages.partialReturn.apiRequests, 0, 'Partial return must reuse covered measurements');
    assert.equal(result.stages.partialReturn.transferredBytes, 0, 'Partial return must not transfer data');
  }
  console.log('PASS navigation', result.representation);
}
if (process.argv[2] === '--verify') {
  const files = process.argv.slice(3);
  assert.ok(files.length, 'Supply at least one benchmark result');
  for (const file of files) verifyNavigation(JSON.parse(require('node:fs').readFileSync(file, 'utf8')));
  return;
}
if (!url || !credentialsPath || !outputPath || !browserPath) throw Error('Set NM_BENCH_URL, NM_BENCH_CREDENTIALS, NM_BENCH_OUTPUT and BROWSER_PATH');
const pause = ms => new Promise(resolve => setTimeout(resolve,ms));
async function until(fn,label,timeout=30000) {
  for (const end=Date.now()+timeout; Date.now()<end;) {
    const value=await fn(); if(value) return value; await pause(50);
  }
  throw Error(label);
}
(async()=>{
  const credentials=JSON.parse(await fs.readFile(credentialsPath,'utf8'));
  const username=process.env.NM_BENCH_USER || 'alice';
  if(typeof credentials[username] !== 'string') throw Error('Missing synthetic account in credentials JSON');
  const profile=await fs.mkdtemp(path.join(os.tmpdir(),'nm-bench-'));
  const proc=spawn(browserPath,['--headless=new','--no-first-run','--disable-background-networking','--use-angle=swiftshader','--enable-unsafe-swiftshader','--remote-debugging-port=0','--window-size=1280,900','--user-data-dir='+profile,'about:blank'],{stdio:'ignore',windowsHide:true});
  let socket;
  try {
    const port=await until(async()=>{try{return (await fs.readFile(path.join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return false}},'browser startup');
    const target=await until(async()=>(await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find(x=>x.type==='page'),'browser target');
    socket=new WebSocket(target.webSocketDebuggerUrl);
    const pending=new Map(), requests=new Map(), completed=[], workerRequests=[];let id=0, phase='initial', networkChanged=Date.now();
    socket.addEventListener('message',event=>{
      const m=JSON.parse(event.data);
      if(m.method==='Network.requestWillBeSent') {
        const requestUrl=m.params.request.url;
        if(requestUrl.startsWith(url) && !requestUrl.includes('openstreetmap')) {
          const pathname=new URL(requestUrl).pathname;
          // Worker script completion can be reported on another CDP target.
          // Track only this resource separately; API requests stay mandatory.
          if(pathname.endsWith('/assets/map-math-worker.js')) workerRequests.push({phase});
          else requests.set(m.params.requestId,{phase,url:pathname});
          networkChanged=Date.now();
        }
      } else if(m.method==='Network.loadingFinished') {
        const item=requests.get(m.params.requestId);
        if(item){item.bytes=m.params.encodedDataLength;completed.push(item);requests.delete(m.params.requestId);networkChanged=Date.now();}
      } else if(m.method==='Network.loadingFailed') { if(requests.delete(m.params.requestId)) networkChanged=Date.now(); }
      if(!m.id)return;const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(Error(m.error.message)):p.resolve(m.result);
    });
    await new Promise(resolve=>socket.addEventListener('open',resolve,{once:true}));
    const cdp=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});socket.send(JSON.stringify({id:n,method,params}));});
    const ev=async expression=>{const r=await cdp('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.text);return r.result.value;};
    const check=(expression,label)=>until(()=>ev(expression),label);
    const metrics=async()=>Object.fromEntries((await cdp('Performance.getMetrics')).metrics.map(m=>[m.name,m.value]));
    const workerTraffic=async stage=>{
      const timings=await ev(`performance.getEntriesByType('resource')
        .filter(e=>new URL(e.name).pathname.endsWith('/assets/map-math-worker.js'))
        .map(e=>({transferSize:e.transferSize,responseEnd:e.responseEnd}))`);
      const indexed=workerRequests.map((item,index)=>({...item,timing:timings[index]})).filter(item=>item.phase===stage);
      const missing=indexed.filter(item=>!item.timing || !(item.timing.responseEnd>0)).length;
      return {requests:indexed.length,bytes:missing?null:indexed.reduce((sum,item)=>sum+item.timing.transferSize,0),missingTimings:missing};
    };
    const settled=async()=>{
      await check(`(() => {
        const status=document.querySelector('#map-status');
        if (!status || status.dataset.preview === 'true') return false;
        const text=status.textContent;
        const traces=document.querySelector('#map-representation')?.value==='traces';
        return traces ? (text.startsWith('Tracés personnels') || text === 'Aucun tracé dans cette vue.')
          : / zone[s]? visible[s]? · Maille/.test(text) && !document.querySelector('#zone-select').disabled;
      })()`,'map settled');
      await until(()=>requests.size===0 && Date.now()-networkChanged>=350,'network quiet');
    };
    await cdp('Runtime.enable');await cdp('Network.enable');await cdp('Performance.enable');
    await cdp('Network.setBlockedURLs',{urls:['https://tile.openstreetmap.org/*']});
    await cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
    const start=Date.now();await cdp('Page.navigate',{url});
    await check("Boolean(document.querySelector('#login-form')?.getClientRects().length) && !document.querySelector('#access').hidden",'login form ready');
    await ev(`document.querySelector('#login-user').value=${JSON.stringify(username)};document.querySelector('#login-pass').value=${JSON.stringify(credentials[username])};document.querySelector('#login-form').requestSubmit();true`);
    await settled();
    await ev(`{const e=document.querySelector('#map-representation');if(!Array.from(e.options).some(o=>o.value===${JSON.stringify(representation)}))throw Error('Unknown representation');e.value=${JSON.stringify(representation)};e.dispatchEvent(new Event('change',{bubbles:true}));true}`);
    if (process.env.NM_BENCH_CENTER) {
      const center=process.env.NM_BENCH_CENTER.split(',').map(Number);
      if(center.length!==3 || center.some(n=>!Number.isFinite(n))) throw Error('NM_BENCH_CENTER must be latitude,longitude,zoom');
      await ev(`map.setView([${center[0]},${center[1]}],${center[2]},{animate:false});true`);
    }
    networkChanged=Date.now();await settled(); const initialMs=Date.now()-start;
    const initialMetrics=await metrics();
    const initialView=await ev('[map.getCenter().lat,map.getCenter().lng,map.getZoom()]');
    const stageResults={};
    async function stage(name,action) {
      phase=name;const before=await metrics(), started=Date.now();await action();networkChanged=Date.now();await settled();const after=await metrics();
      const records=completed.filter(r=>r.phase===name);
      const worker=await workerTraffic(name);
      stageResults[name]={elapsedMs:Date.now()-started,requests:records.length+worker.requests,apiRequests:records.filter(r=>r.url.includes('/api/')).length,transferredBytes:worker.bytes===null?null:records.reduce((n,r)=>n+(r.bytes||0),0)+worker.bytes,workerScript:worker,taskMs:1000*(after.TaskDuration-before.TaskDuration),scriptMs:1000*(after.ScriptDuration-before.ScriptDuration),heapUsedBytes:after.JSHeapUsedSize,heapTotalBytes:after.JSHeapTotalSize};
    }
    const rect=await ev(`(()=>{const r=document.querySelector('#map').getBoundingClientRect();return {x:r.x+r.width*.55,y:r.y+Math.min(r.height*.5,350)}})()`);
    await stage('pan2s',async()=>{
      await ev("window.__benchFrames=[];window.__benchActive=true;requestAnimationFrame(function tick(t){if(window.__benchActive){window.__benchFrames.push(t);requestAnimationFrame(tick)}});true");
      await cdp('Input.dispatchMouseEvent',{type:'mousePressed',x:rect.x,y:rect.y,button:'left',clickCount:1});
      for(let i=1;i<=40;i++){await cdp('Input.dispatchMouseEvent',{type:'mouseMoved',x:rect.x+i*3,y:rect.y,button:'left',buttons:1});await pause(50);}
      await cdp('Input.dispatchMouseEvent',{type:'mouseReleased',x:rect.x+120,y:rect.y,button:'left',clickCount:1});
      await ev('window.__benchActive=false;true');
    });
    const frames=await ev('window.__benchFrames');const gaps=frames.slice(1).map((t,i)=>t-frames[i]);
    stageResults.pan2s.frames=frames.length;stageResults.pan2s.maxFrameGapMs=gaps.length?Math.max(...gaps):null;
    await stage('return',()=>ev(`map.setView([${initialView[0]},${initialView[1]}],${initialView[2]},{animate:false});true`));
    await stage('zoom',()=>ev('map.setZoom(map.getZoom()+1,{animate:false});true'));
    await stage('palette',()=>ev("{const e=document.querySelector('#map-indicator');e.value='mean';e.dispatchEvent(new Event('change',{bubbles:true}));true}"));
    await stage('partialPan',()=>ev('map.panBy([240,0],{animate:false});true'));
    await stage('partialReturn',()=>ev('map.panBy([-120,0],{animate:false});true'));
    phase='finished';
    const version=await cdp('Browser.getVersion');
    const initialTraffic=completed.filter(r=>r.phase==='initial').reduce((a,r)=>({requests:a.requests+1,apiRequests:a.apiRequests+(r.url.includes('/api/')?1:0),transferredBytes:a.transferredBytes+(r.bytes||0)}),{requests:0,apiRequests:0,transferredBytes:0});
    const initialWorker=await workerTraffic('initial');
    initialTraffic.requests+=initialWorker.requests;
    initialTraffic.transferredBytes=initialWorker.bytes===null?null:initialTraffic.transferredBytes+initialWorker.bytes;
    const result={method:'headless Chromium, 1280x900, fresh profile, OSM blocked, synthetic NUC fixture',fixture:process.env.NM_BENCH_FIXTURE || 'synthetic',representation,browser:version.product,node:process.versions.node,initialMs,initial:{...initialTraffic,workerScript:initialWorker,taskMs:1000*initialMetrics.TaskDuration,scriptMs:1000*initialMetrics.ScriptDuration,heapUsedBytes:initialMetrics.JSHeapUsedSize,heapTotalBytes:initialMetrics.JSHeapTotalSize},stages:stageResults};
    await fs.writeFile(outputPath,JSON.stringify(result,null,2)+'\n');console.log(JSON.stringify(result));
  } finally {
    socket?.close();proc.kill();await pause(250);await fs.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});
  }
})().catch(error=>{console.error(error.stack);process.exitCode=1});
