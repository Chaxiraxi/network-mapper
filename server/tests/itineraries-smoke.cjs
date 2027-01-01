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
const comparison = []; const calls = []; let groupCalls=0, detailCalls=[], emptyRoutes=false; const paths=[{direction:'forward',coordinates:[[46.75,8.05],[46.751,8.07],[46.8,8.1]]},{direction:'reverse',coordinates:[[46.8,8.1],[46.77,8.08],[46.75,8.05]]}]; const group={id:'route-a',start:[46.75,8.05],end:[46.8,8.1],lastMs:1700000000000,trips:3,forwardTrips:2,reverseTrips:1,paths}; let enabled=false, eligible=true, hold=0, rejects=false, writes=0; let thresholds={unfiltered:1,operator:1,period:1,operatorPeriod:1};
const inferredTypes={'.js':'text/javascript','.css':'text/css','.html':'text/html'};
const api = http.createServer((req,res) => {
  const url = new URL(req.url,'http://fixture');
  const send = payload => {if(!res.destroyed){res.setHeader('Content-Type','application/json');res.end(JSON.stringify(payload));}};
  switch (url.pathname) {
    case '/api/v1/auth/me': return send({accountId:'synthetic',username:'demo'});
    case '/api/v1/trips': return send({trips:[trip],nextOffset:null});
    case '/api/v1/trips/'+uuid: return send(trip);
    case '/api/v1/community/settings': {
      if(req.method==='PUT') { let chunks=''; req.on('data',b=>chunks+=b); req.on('end',()=>{ writes++; enabled=JSON.parse(chunks).enabled; send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds}); }); return; }
      return send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds});
    }
    case '/api/v1/community/thresholds': {
      let chunks=''; req.on('data',b=>chunks+=b); req.on('end',()=>{ thresholds=JSON.parse(chunks); send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds}); }); return;
    }
    case '/api/v1/community/map/filters': {
      if(rejects||!enabled||!eligible){res.statusCode=403;return send({error:'Refus'});}
      return send({operators:[{id:'22801',label:'Opérateur A'}]});
    }
    case '/api/v1/community/map': {
      const query=Object.fromEntries(url.searchParams);calls.push({...query,shared:true});
      if(rejects||!enabled||!eligible){res.statusCode=403;return send({error:'Refus'});}
      return setTimeout(()=>send({cells:[{...cell,accounts:2,historical:true,lowReliability:true}],resolution:+query.resolution,threshold:1,
        paths:[{uuid,segments:[{state:'observed',coordinates:[[46.75,8.05],[46.8,8.1]]}]}]}),hold);
    }
    case '/api/v1/compare/filters': {
      const devices=[{id:'phone-a',label:'Téléphone identique'},{id:'phone-b',label:'Téléphone identique'}];
      return send({devices,operators:[{id:'slow',label:'Lent'},{id:'fast',label:'Rapide'}],communityAccess:enabled&&eligible});
    }
    case '/api/v1/compare/map': {
      const query=Object.fromEntries(url.searchParams);
      comparison.push({...query, at:Date.now()});
      if(query.mode==='community'&&(!enabled||!eligible)){res.statusCode=403;return send({error:'Refus'});}
      const delta=query.operator==='slow'?81:query.operator==='fast'?-13:(query.mode==='community'?-12:12);
      const comparableMs=6000;
      const expectedOutageMs=2100;
      const comparableOutageMs=expectedOutageMs+delta*comparableMs/100;
      const comparable={observedMs:10000,outageMs:comparableOutageMs+500,comparableMs,comparableOutageMs,expectedOutageMs,
        excessOutageMs:delta*comparableMs/100,excessPoints:delta,excessMinutesPerHour:delta*.6,coverage:.6,lowReliability:true,
        nonComparableMs:4000,outageOnNonComparableMs:500,unknownOperatorMs:2000,otherOperators:[{id:'22801',label:'Contexte A',rate:.2,observedMs:4000}],
        sameModel:{comparableMs:5500,expectedOutageMs:2000,excessPoints:delta-1}};
      const noReference={observedMs:3000,outageMs:1000,comparableMs:0,comparableOutageMs:0,expectedOutageMs:null,
        excessOutageMs:null,excessPoints:0,excessMinutesPerHour:0,coverage:0,lowReliability:false,nonComparableMs:3000,unknownOperatorMs:1000};
      const goodCell={id,bounds,...comparable};
      const badCell={id:'9/268/180',bounds:[8.0,46.60,8.10,46.70],...noReference};
      return setTimeout(()=>send({resolution:+query.resolution,summary:comparable,cells:[goodCell,badCell],threshold:query.mode==='community'?2:1,
        paths:[{uuid,segments:[]}]}),query.operator==='slow'?900:30);
    }
    case '/api/v1/itineraries': groupCalls++; return send({groups:emptyRoutes?[]:[group],nextOffset:null,indexing:false,unassignedTrips:1});
    case '/api/v1/itineraries/route-a': detailCalls.push(url.searchParams.get('direction')); return send({group,paths,trips:[{...trip,direction:url.searchParams.get('direction')||'forward'}],nextOffset:null});
    case '/api/v1/map/filters': return send({devices:[{id:'one',label:'Téléphone A'}],operators:[{id:'slow',label:'Lent'},{id:'fast',label:'Rapide'}],indexing:false});
    case '/api/v1/map/cell': return send({cell,revision:1,devices:[{...cell,id:'one',label:'Téléphone A'}]});
    case '/api/v1/map': {
      const query=Object.fromEntries(url.searchParams);
      calls.push(query);
      const rate=query.operator==='slow' ? .81 : query.operator==='fast' ? .23 : cell.rate;
      return setTimeout(() => send({version:1,revision:1,indexing:false,resolution:+query.resolution,
        extent:bounds,cells:[{...cell,rate}],paths:[{uuid,segments:[{state:'observed',coordinates:[[46.75,8.05],[46.8,8.1]]}]}],pathsTruncated:false}),
        query.operator==='slow' ? 760 : 25);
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
  const exe=process.env.BROWSER_PATH || (process.env.LOCALAPPDATA && path.join(process.env.LOCALAPPDATA,'BraveSoftware/Brave-Browser/Application/brave.exe'));
  if (!exe) throw new Error('Set BROWSER_PATH to a Chromium-compatible browser executable');
  const proc=spawn(exe,['--headless=new','--no-first-run','--disable-background-networking','--use-angle=swiftshader','--enable-unsafe-swiftshader','--remote-debugging-port=0','--window-size=1320,920','--user-data-dir='+profile,'about:blank'],{stdio:'ignore',windowsHide:true});
  let sock;
  try {
    const port=await until(async()=>{try{return (await fsAsync.readFile(path.join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return false}},'Chrome ready');
    const target=(await (await fetch('http://127.0.0.1:'+port+'/json/list')).json()).find(x=>x.type==='page');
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
    const update=(id,value)=>ev(`{const input=document.querySelector('${id}');input.value='${value}';input.dispatchEvent(new Event('change',{bubbles:true}));}`);
    await cdp('Runtime.enable');await cdp('Network.enable');
    await cdp('Network.setBlockedURLs',{urls:['https://tile.openstreetmap.org/*']});
    await cdp('Page.navigate',{url:'http://127.0.0.1:'+api.address().port});
    function click(id){return ev("document.querySelector('"+id+"').click()");}
    await check("document.querySelector('#zone-select')?.options.length>1",'Default map visible');
    assert.equal(groupCalls,0);
    await click('#tab-itineraries');
    await check("document.querySelector('#itinerary-list').textContent.includes('3 passages · 2 allers · 1 retour')",'List and both directions');
    assert.ok(await ev("document.querySelector('#itinerary-list canvas').getContext('2d').getImageData(0,0,640,220).data.some(x=>x!==0)"));
    await click('#itinerary-list button');
    await check("document.querySelector('#itinerary-trips button') && !document.querySelector('#itinerary-detail').hidden",'Group history opened');
    await update('#itinerary-direction','reverse');
    await check("document.querySelector('#itinerary-trips').textContent.includes('Retour')",'Reverse filter');
    assert.equal(detailCalls.at(-1),'reverse');
    await click('#itinerary-trips button');
    await check("document.querySelector('#map-title').textContent==='Détail du trajet' && !document.querySelector('#trip-metrics').hidden",'Trip detail');
    await click('#back-to-map');
    await check("!document.querySelector('#itineraries').hidden && document.querySelector('#itinerary-trips').textContent.includes('Retour')",'Return to same group and direction');
    await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:800,deviceScaleFactor:1,mobile:true});
    await click('#tab-settings'); await click('#theme-dark'); await click('#tab-itineraries');
    await check("document.documentElement.dataset.theme==='dark' && document.querySelector('#itinerary-trips').textContent.includes('Retour')",'Dark mobile group');
    assert.equal(await ev("document.documentElement.scrollWidth>innerWidth"),false);
    emptyRoutes=true; await click('#itinerary-back');
    await check("document.querySelector('#itinerary-status').textContent.includes('Aucun itinéraire')",'Empty list');
    assert.deepEqual(exceptions,[]);
    console.log('PASS itinerary tabs, actual paths, directions, trip return, mobile/dark, empty state.');  } finally {
    sock?.close();
    proc.kill();
    await pause(300);
    await fsAsync.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});
    api.closeAllConnections();
    api.close();
  }
})().catch(x=>{console.error(x.stack);process.exitCode=1;});








