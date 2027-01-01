const fs = require('node:fs');
const fsAsync = require('node:fs/promises');
const http = require('node:http');
const path = require('node:path');
const os = require('node:os');
const {spawn} = require('node:child_process');
const assert = require('node:assert/strict');
const web = path.resolve('server/app/web');
const scratch = os.tmpdir();
const bounds = [7.9,46.5,8.45,47.1];
const id = '9/267/180';
const uuid = '183a4880-f814-4ff6-9042-4d3c8e3da209';
const trip = {uuid, status:'completed', startedUtcMs:1700000000000, observedMs:4000, outageMs:500, outageCount:1,
  points:[[0,46.75,8.05],[4000,46.8,8.1]], observed:[[0,4000]], outages:[[1000,1500]], recoveries:[]};
const cell = {id, bounds, observedMs:16000, outageMs:2000, trips:3, affectedTrips:2, devices:2, rate:.125};
const calls = [];
const actions = [];
const payloads = [];
let participation = 'active';
let suspendedAtMs = null;
let enabled = true;
let hold = 0;
let personalMapRequests = 0;
let thresholds = {unfiltered:1, operator:1, period:1, operatorPeriod:1};
const eligible = true;
const inferredTypes={'.js':'text/javascript','.css':'text/css','.html':'text/html'};
const api = http.createServer((req,res) => {
  const url = new URL(req.url,'http://fixture');
  const send = payload => {if(!res.destroyed){res.setHeader('Content-Type','application/json');res.end(JSON.stringify(payload));}};
  switch (url.pathname) {
    case '/api/v1/auth/me': return send({accountId:'synthetic',username:'demo'});
    case '/api/v1/trips': return send({trips:[trip],nextOffset:null});
    case '/api/v1/trips/'+uuid: return send(trip);
    case '/api/v1/community/settings': {
      if(req.method==='PUT') { let chunks=''; req.on('data',b=>chunks+=b); req.on('end',()=>{ const payload=JSON.parse(chunks); payloads.push(payload); const {action}=payload; actions.push(action); enabled=action==='enable'; participation=enabled?'active':action==='suspend'?'suspended':'off'; suspendedAtMs=participation==='suspended'?Date.UTC(2027,0,1,15):null; send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds,participation,suspendedAtMs}); }); return; }
      return send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds,participation,suspendedAtMs});
    }
    case '/api/v1/community/thresholds': {
      let chunks=''; req.on('data',b=>chunks+=b); req.on('end',()=>{ thresholds=JSON.parse(chunks); send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds}); }); return;
    }
    case '/api/v1/community/map/filters': {
      if(!enabled||!eligible){res.statusCode=403;return send({error:'Refus'});}
      return send({operators:[{id:'22801',label:'Opérateur A'}]});
    }
    case '/api/v1/community/map': {
      const query=Object.fromEntries(url.searchParams);calls.push({...query,shared:true});
      if(!enabled||!eligible){res.statusCode=403;return send({error:'Refus'});}
      return setTimeout(()=>send({cells:[{...cell,accounts:2,historical:true,lowReliability:true}],resolution:+query.resolution,threshold:1,
        paths:[{uuid,segments:[{state:'observed',coordinates:[[46.75,8.05],[46.8,8.1]]}]}]}),hold);
    }
    case '/api/v1/itineraries': return send({groups:[],revision:1,nextOffset:null,indexing:false,unassignedTrips:0});
    case '/api/v1/map/filters': return send({devices:[{id:'one',label:'Téléphone A'}],operators:[{id:'slow',label:'Lent'},{id:'fast',label:'Rapide'}],indexing:false});
    case '/api/v1/map/cell': return send({cell,revision:1,devices:[{...cell,id:'one',label:'Téléphone A'}]});
    case '/api/v1/map': {
      const query=Object.fromEntries(url.searchParams);
      calls.push(query);
      personalMapRequests++;
      const rate=query.operator==='slow' ? .81 : query.operator==='fast' ? .23 : cell.rate;
      return setTimeout(() => send({version:1,revision:1,indexing:false,resolution:+query.resolution,
        extent:bounds,cells:[{...cell,rate}],paths:[{uuid,segments:[{state:'observed',coordinates:[[46.75,8.05],[46.8,8.1]]}]}],pathsTruncated:false}),
        personalMapRequests===2 ? 800 : query.operator==='slow' ? 760 : 25);
    }
  }
  const file= url.pathname==='/' ? 'index.html' : url.pathname.slice('/assets/'.length);
  if (!(url.pathname==='/' || url.pathname.startsWith('/assets/')) || file.includes('/') || !fs.existsSync(path.join(web,file))) {
    res.writeHead(404).end();return;
  }
  res.setHeader('Content-Type',inferredTypes[path.extname(file)] || 'text/plain');
  fs.createReadStream(path.join(web,file)).pipe(res);
});
const pause=ms=>new Promise(r=>setTimeout(r,ms));
async function until(f, label, timeout=9000) {
  for(const stop=Date.now()+timeout;Date.now()<stop;) {
    const value=await f();if(value)return value;
    await pause(50);
  }
  throw new Error(label);
}
(async()=>{
  await new Promise(resolve=>api.listen(0,'127.0.0.1',resolve));
  const profile=await fsAsync.mkdtemp(path.join(scratch,'browser-'));
  const exe=process.env.BROWSER_PATH || path.join(process.env.LOCALAPPDATA || '', 'BraveSoftware/Brave-Browser/Application/brave.exe');
  const proc=spawn(exe,['--headless=new','--no-first-run','--disable-background-networking','--use-angle=swiftshader','--enable-unsafe-swiftshader','--remote-debugging-port=0','--window-size=1320,920','--user-data-dir='+profile,'about:blank'],{stdio:'ignore',windowsHide:true});
  let sock;
  try {
    const port=await until(async()=>{try{return (await fsAsync.readFile(path.join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return false}},'Chrome ready');
    const target=await until(async()=> (await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()).find(x=>x.type==='page'),'Browser page');
    sock=new WebSocket(target.webSocketDebuggerUrl);
    const inflight=new Map(), exceptions=[];
    let seq=0;
    sock.addEventListener('message',event=>{
      const msg=JSON.parse(event.data);
      if(msg.method==='Runtime.exceptionThrown') exceptions.push(msg.params.exceptionDetails.exception?.description || msg.params.exceptionDetails.text);
      if(!msg.id)return;
      const {resolve,reject}=inflight.get(msg.id);
      inflight.delete(msg.id);
      msg.error ? reject(new Error(JSON.stringify(msg.error))) : resolve(msg.result);
    });
    await new Promise(resolve=>sock.addEventListener('open',resolve,{once:true}));
    const cdp=(method,params={})=>new Promise((resolve,reject)=>{const id=++seq;inflight.set(id,{resolve,reject});sock.send(JSON.stringify({id,method,params}));});
    const ev=async expression=>{
      const response=await cdp('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
      if(response.exceptionDetails) throw new Error(response.exceptionDetails.exception?.description || response.exceptionDetails.text);
      return response.result.value;
    };
    const check=async (script,label)=>until(()=>ev(script),label);
    await cdp('Runtime.enable');await cdp('Network.enable');
    await cdp('Network.setBlockedURLs',{urls:['https://tile.openstreetmap.org/*']});
    await cdp('Page.navigate',{url:'http://127.0.0.1:'+api.address().port});
    function click(id){return ev("document.querySelector('"+id+"').click()");}
    await check("document.querySelector('#zone-select')?.options.length>1",'Default map visible');
    await check(`!document.querySelector('#zone-select').disabled && Boolean(document.querySelector('#zone-select option[value="${id}"]'))`, 'First zone is selectable');
    await ev(`{const e=document.querySelector('#zone-select');e.value=${JSON.stringify(id)};e.dispatchEvent(new Event('change',{bubbles:true}));}`);
    await until(()=>personalMapRequests>=2,'Viewport refresh after initial fit');
    await check("document.querySelector('#map-status').textContent.includes('zone') && !document.querySelector('#zone-select').disabled",'Viewport settled after initial fit');
    assert.equal(await ev("document.querySelector('#zone-select').value"),id,'First selection survives initial viewport refresh');
    await check("!document.querySelector('#map-mode-community').hidden",'Community access');
    await ev("{const frame=document.createElement('iframe');frame.id='peer';frame.style='position:absolute;top:1800px;left:0;width:300px;height:700px';frame.src='/';document.body.append(frame);}");
    const find = s => 'document.querySelector('+JSON.stringify(s)+')';
    const other = s => 'document.querySelector("#peer")?.contentDocument?.querySelector('+JSON.stringify(s)+')';
    await check(other('#map-mode-community')+'?.hidden===false','Peer active');
    await ev(other('#map-mode-community')+'.click()');
    await check(other('#map-title')+"?.textContent==='Carte Communauté'",'Peer shared map');
    await check(other('#map-operator')+'?.options.length>1','Peer community facets visible');
    await check(other('#zone-select')+'?.options.length>1','Peer community cells visible');
    const beforeSameView = calls.filter(call=>call.shared).length;
    await ev("document.querySelector('#peer').contentWindow.eval('map.fire(\\\"moveend\\\");true')");
    await until(()=>calls.filter(call=>call.shared).length>beforeSameView,'Community refreshes even with identical viewport');
    // A response arrives after leaving the map; it must not revive its overlay.
    hold=1000;
    const closeRequests=calls.filter(call=>call.shared).length;
    await ev("{const f="+other('#map-operator')+";f.selectedIndex=0;f.dispatchEvent(new Event('change',{bubbles:true}));}");
    await until(()=>calls.filter(call=>call.shared).length>closeRequests,'Request before closing map');
    // Queue a real Leaflet Canvas redraw and close the map in the same task.
    // The old renderer must cancel that pending frame before its context disappears.
    const queued = await ev(`(() => {
      const w=document.querySelector('#peer').contentWindow;
      const map=w.eval('map'), routes=w.eval('routeLayers');
      const renderer=routes.canvasRenderer({padding:0});
      const shape=w.L.rectangle([[46.74,8.02],[46.75,8.03]],{renderer}).addTo(map);
      renderer._requestRedraw(shape);
      shape.remove();
      routes.removeCanvas(renderer);
      // Simulate a callback already dequeued before removal; cancellation alone
      // cannot prevent this call on every browser scheduling order.
      renderer._redraw();
      w.document.querySelector('#tab-itineraries').click();
      return true;
    })()`);
    assert.equal(queued, true, 'Canvas redraw queued before closing map');
    await pause(1100);
    await check(other('#itinerary-list')+'?.offsetParent !== null','Closed map remains closed after late response');
    await ev(other('#tab-trips')+'.click()');
    await check(other('#map-title')+"?.textContent==='Carte Communauté'",'Reopen community map');
    await check(other('#map-operator')+'?.options.length>1','Facets restored');

    const sharedRequests=calls.filter(call=>call.shared).length;
    await ev("{const f="+other('#map-operator')+";f.selectedIndex=0;f.dispatchEvent(new Event('change',{bubbles:true}));}");
    await until(()=>calls.filter(call=>call.shared).length > sharedRequests,'Delayed community result in flight');
    await click('#tab-settings');
    await click('#theme-dark');
    await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:800,deviceScaleFactor:1,mobile:true});
    await click('#community-membership');
    assert.equal(await ev(find('#community-stop')+'.open'),true);
    await ev('window.scrollTo(0,0)');
    assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false);
    await click('#community-stop-cancel');
    assert.deepEqual(actions,[]);
    await click('#community-membership');
    await click('#community-confirm-suspend');
    await check(find('#community-participation')+".textContent.includes('1 janv. 2027')",'Suspension cutoff');
    await check(other('#map-mode-community')+'?.hidden===true','Peer revoked access');
    await check(other('#map-title')+"?.textContent==='Carte personnelle'",'Peer personal map retained');
    await pause(1100);
    assert.equal(await ev(other('#map-mode-community')+'.hidden'),true);
    assert.equal(await ev(find('#community-withdraw-suspended')+'.hidden'),false);
    await click('#community-membership');
    await check(find('#community-consent')+'.open && !'+find('#community-consent-ack')+'.disabled && '+find('#community-consent-thresholds').valueOf()+'.textContent.includes("1")', 'Current consent and thresholds');
    await click('#community-consent-ack');
    await check('!'+find('#community-consent-confirm')+'.disabled', 'Resume enabled after acknowledgement');
    await click('#community-consent-confirm');
    await check(find('#community-participation')+".textContent.includes('Participation active')",'Resume eligible');
    await check(other('#map-mode-community')+'?.hidden===false','Peer access returned');
    await click('#community-membership');
    await click('#community-confirm-suspend');
    await check(find('#community-withdraw-suspended')+'?.hidden===false && !'+find('#community-stop')+'.open','Suspend again');
    await click('#community-withdraw-suspended');
    assert.equal(await ev(find('#community-suspend-option')+'.hidden'),true);
    await click('#community-confirm-withdraw');
    await check(find('#community-participation')+".textContent.includes('Participation désactivée')",'Full withdrawal');
    assert.deepEqual(actions, ['suspend','enable','suspend','withdraw']);
    assert.deepEqual(payloads[1].expectedThresholds, {unfiltered:1,operator:1,period:1,operatorPeriod:1});
    await click('#tab-trips');
    await check(find('#history-list')+'.children.length>0','Private history still visible');
    assert.deepEqual(exceptions,[]);
    console.log('PASS map close and revocation with late replies, consent resume, full withdrawal and private history.');  } finally {
    sock?.close();
    proc.kill();
    await pause(250);
    await fsAsync.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});
    api.closeAllConnections();
    api.close();
  }
})().catch(x=>{console.error(x.stack);process.exitCode=1;});














