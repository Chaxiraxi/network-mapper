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
const cell = {id, bounds, observedMs:16000, outageMs:2000, trips:3, affectedTrips:2, devices:2, rate:.125,meanTripRate:0};
const comparison = [];
const calls = [];
const actions = [];
let enabled = true;
let eligible = true;
let rejects = false;
let writes = 0;
let hold = 0;
let participation = 'active';
let suspendedAtMs = null;
let thresholds = {unfiltered:1, operator:1, period:1, operatorPeriod:1};
let releasePreferencesGet;
let releasePreferencesPut;
const inferredTypes={'.js':'text/javascript','.css':'text/css','.html':'text/html'};
const api = http.createServer((req,res) => {
  const url = new URL(req.url,'http://fixture');
  const send = payload => {if(!res.destroyed){res.setHeader('Content-Type','application/json');res.end(JSON.stringify(payload));}};
  switch (url.pathname) {
    case '/api/v1/map/preferences':
      if(req.method==='GET') { releasePreferencesGet=()=>send({indicator:process.env.MAP_PREF_SAME === '1' ? 'cumulative' : 'meanTripRate',missingStyle:'hatched'}); return; }
      {let body='';req.on('data',v=>body+=v);req.on('end',()=>{
        const value=JSON.parse(body); actions.push(value);
        if(value.missingStyle==='gray'){res.statusCode=503;send({error:'Échec test'});return;}
        releasePreferencesPut=()=>send(value);
      });return;}
    case '/api/v1/auth/me': return send({accountId:'synthetic',username:'demo'});
    case '/api/v1/trips': return send({trips:[trip],nextOffset:null});
    case '/api/v1/trips/'+uuid: return send(trip);
    case '/api/v1/community/settings': {
      if(req.method==='PUT') { let chunks=''; req.on('data',b=>chunks+=b); req.on('end',()=>{ writes++; const {action}=JSON.parse(chunks); actions.push(action); enabled=action==='enable'; participation=enabled?'active':action==='suspend'?'suspended':'off'; suspendedAtMs=participation==='suspended'?Date.UTC(2027,0,1,15):null; send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds,participation,suspendedAtMs}); }); return; }
      return send({enabled,eligible,access:enabled&&eligible,admin:true,thresholds,participation,suspendedAtMs});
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
      return setTimeout(()=>send({cells:[{...cell,accounts:2,meanTripRate:.50,...(query.quality?{quality:{score:50,partial:true,estimated:true,availabilityOnly:false}}:{}),historical:true,windowStartMs:Date.UTC(2026,6,3),windowEndMs:Date.UTC(2026,9,1),lowReliability:true}],resolution:+query.resolution,threshold:1,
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
    case '/api/v1/map/filters': return send({devices:[{id:'one',label:'Téléphone A'},{id:'unknown',label:'Non attribué'}],operators:[{id:'slow',label:'Lent'},{id:'fast',label:'Rapide'}],indexing:false});
    case '/api/v1/map/cell': return send({cell,revision:1,devices:[{...cell,id:'one',label:'Téléphone A'}]});
    case '/api/v1/map': {
      const query=Object.fromEntries(url.searchParams);
      calls.push({...query,deviceIds:url.searchParams.getAll('deviceId')});
      const rate=query.operator==='slow' ? .81 : query.operator==='fast' ? .23 : cell.rate;
      if (process.env.MAP_PREF_RETURN === '1') {
        const input={quality:false,incidentsComplete:true,incidents:[],
          pieces:[['trip-a','device-a',0,3500,3500,0],['trip-a','device-a',3500,4000,500,1]],
          labels:[['device-a','Téléphone A']],metrics:[]};
        return setTimeout(() => send({version:1,revision:1,indexing:false,resolution:+query.resolution,
          extent:bounds,compute:'client',inputVersion:1,transportVersion:1,
          tiles:[{id:'7/125/88',key:'A'.repeat(43),cells:[{id,bounds:[8.73,47.19,8.77,47.21],input}]}],paths:[],pathsTruncated:false}),25);
      }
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
    const update=(id,value)=>ev(`{const input=document.querySelector('${id}');input.value='${value}';input.dispatchEvent(new Event('change',{bubbles:true}));}`);
    await cdp('Runtime.enable');await cdp('Network.enable');
    if (process.env.MAP_PREF_RETURN === '1') {
      await cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
    }
    await cdp('Network.setBlockedURLs',{urls:['https://tile.openstreetmap.org/*']});
    await cdp('Page.navigate',{url:'http://127.0.0.1:'+api.address().port});
    function click(id){return ev("document.querySelector('"+id+"').click()");}
    await check("document.querySelector('#zone-select')?.options.length>1",'Default map visible');
    await until(()=>typeof releasePreferencesGet==='function','Preferences GET reached server');
    if (process.env.MAP_PREF_RETURN === '1') {
      releasePreferencesGet();
      await check("!document.querySelector('#zone-select').disabled",'Initial viewport settled');
      const beforeCenter=calls.length;
      await ev('map.setView([47.2,8.75],13,{animate:false});true');
      await until(()=>calls.length>beforeCenter,'Target viewport requested');
      await check("!document.querySelector('#zone-select').disabled",'Target viewport settled');
      const original=await ev('[map.getCenter().lat,map.getCenter().lng,map.getZoom()]');
      const requested=calls.at(-1).bbox.split(',').map(Number);
      const beforePan=calls.length;
      await ev('map.panBy([120,0],{animate:false});true');
      await until(()=>calls.length>beforePan,'Changed viewport requested');
      await check("!document.querySelector('#zone-select').disabled",'Changed viewport settled');
      const beforeReturn=calls.length;
      await ev(`map.setView([${original[0]},${original[1]}],${original[2]},{animate:false});true`);
      await pause(500); // Allow the 180 ms viewport debounce to elapse.
      assert.equal(calls.length,beforeReturn,'Covered return must not request data again');
      const actual=await ev(`(()=>{const b=map.getBounds();return [b.getWest(),b.getSouth(),b.getEast(),b.getNorth()]})()`);
      assert.ok(requested[0]<=actual[0] && requested[1]<=actual[1] && requested[2]>=actual[2] && requested[3]>=actual[3],
        'The cached data must cover the returned viewport');
      await ev('map.panBy([-80,0],{animate:false});true');
      await until(()=>calls.length>beforeReturn,'A pan beyond the cached coverage must revalidate');
      console.log('PASS Worker tile return at 47.2,8.75,z13 and viewport coverage.');
      return;
    }
    if (process.env.MAP_PREF_SAME === '1') {
      await check("!document.querySelector('#zone-select').disabled && document.querySelector('#map-status').textContent.includes('zone')",'Initial viewport settled');
      const before=calls.filter(call=>!call.shared).length;
      releasePreferencesGet();
      await check("document.documentElement.dataset.missingStyle==='hatched'",'Identical default applied');
      await pause(500); // Observe one debounce interval after the preference response.
      assert.equal(calls.filter(call=>!call.shared).length,before,'Identical default must not re-request map');
      console.log('PASS identical default does not duplicate map request');
      return;
    }
    if (process.env.MAP_PREF_MANUAL === '1') await update('#map-indicator','quality');
    await click('#tab-settings'); await update('#map-default-indicator','quality');
    await click('#tab-trips');
    if (process.env.MAP_PREF_TRIP === '1') {
      await check("Boolean(document.querySelector('#history-list button'))",'Synthetic trip available');
      await click('#history-list button');
      await check("!document.querySelector('#back-to-map').hidden",'Trip detail open');
    } else await click('#map-mode-compare');
    releasePreferencesGet();
    await check("document.documentElement.dataset.missingStyle==='hatched'",'GET while another view is open');
    assert.equal(await ev("document.querySelector('#map-default-indicator').value"),'quality');
    if (process.env.MAP_PREF_TRIP === '1') await click('#back-to-map');
    else await click('#map-mode-personal');
    assert.equal(await ev("document.querySelector('#map-indicator').value"),process.env.MAP_PREF_MANUAL === '1' ? 'quality' : 'mean');
    await click('#tab-settings');
    await update('#map-missing-style','transparent');
    await click('#map-preferences-form button');
    await until(()=>typeof releasePreferencesPut==='function','Preferences PUT reached server');
    await update('#map-missing-style','gray');
    releasePreferencesPut();
    await check("document.querySelector('#map-preferences-status').textContent.includes('restent à enregistrer')",'PUT while editing a draft');
    assert.equal(await ev("document.querySelector('#map-missing-style').value"),'gray');
    assert.deepEqual(actions.at(-1),{indicator:'quality',missingStyle:'transparent'});
    await click('#map-preferences-form button');
    await check("document.querySelector('#map-preferences-status').textContent==='Échec test'",'Rejected PUT leaves applied preference intact');
    assert.equal(await ev("document.documentElement.dataset.missingStyle"),'transparent');
    await click('#tab-trips');
    async function checkResponsive() {
    for (const width of [320,390,768,1024,1280]) {
      await cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<600});
      await update('#map-indicator','mean');
      for (const open of [false,true]) {
        await ev(`document.querySelector('#map-device-field').open=${open}`);
        const fields=await ev(`['#map-indicator','#map-operator','#map-period'].map(selector=>{
          const el=document.querySelector(selector), style=getComputedStyle(el), ctx=document.createElement('canvas').getContext('2d');
          ctx.font=[style.fontStyle,style.fontWeight,style.fontSize,style.fontFamily].join(' ');
          const options=Array.from(el.options).filter(option=>!option.hidden && !option.disabled);
          const widest=options.reduce((best, option)=>ctx.measureText(option.textContent).width>ctx.measureText(best).width ? option.textContent : best, '');
          return {id:el.id,available:el.clientWidth-parseFloat(style.paddingLeft)-Math.max(parseFloat(style.paddingRight),22),width:ctx.measureText(widest).width,label:widest};
        })`);
        for (const field of fields) assert.ok(field.available >= field.width, `Truncated ${field.id} at ${width}px, device list open=${open}: ${JSON.stringify(field)}`);
        assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false);
      }
      await ev("document.querySelector('#map-device-field').open=false");
    }
    }
    await checkResponsive();
    await check("!document.querySelector('#map-mode-community').hidden",'Community access');
    const find=s=>'document.querySelector('+JSON.stringify(s)+')';
    await check("!document.querySelector('#zone-select').disabled",'Zones interactive');
    await update('#zone-select',id);
    await check(find('#zone-mean-rate')+".textContent.includes('0')",'Personal zero rate');
    await update('#map-indicator','quality');
    await click('#map-mode-community');
    await check(find('#map-title')+".textContent==='Carte Communauté' && "+find('#zone-select')+".options.length>1",'Shared results');
    assert.equal(await ev(find('#map-indicator')+".value"),'outage');
    await checkResponsive();
    await update('#map-indicator','quality');
    for (const representation of ['square','hex','heat']) {
      await update('#map-representation',representation);
      for (const theme of ['light','dark','system']) {
        await click('#tab-settings');
        await click('#theme-'+theme);
        await click('#tab-trips');
        await check("!document.querySelector('#zone-select').disabled",'Community map ready after settings');
        assert.equal(await ev(find('#map-indicator')+'.value'),'quality');
        assert.equal(await ev(find('#quality-legend')+'.hidden'),false,`Quality legend after ${theme}/${representation}`);
        assert.equal(await ev(find('#zone-legend')+'.hidden'),true,`Rate legend hidden after ${theme}/${representation}`);
        assert.match(await ev(find('#quality-legend-title')+'.textContent'),/Qualité communautaire/);
      }
    }
    await update('#map-representation','square');
    await update('#map-indicator','mean');
    assert.equal(await ev(find('#quality-legend')+'.hidden'),true,'Rate mode hides quality legend');
    assert.equal(await ev(find('#zone-legend')+'.hidden'),false,'Rate mode displays rate legend');
    await check(find('#zone-select')+".options.length>1 && "+find('#zone-select')+".textContent.includes('50')",'Mean colors/labels');
    await check("!document.querySelector('#zone-select').disabled",'Zones interactive');
    await update('#zone-select',id);
    assert.match(await ev(find('#zone-rate')+".textContent"),/12,5/);
    assert.match(await ev(find('#zone-mean-rate')+".textContent"),/50/);
    assert.match(await ev(find('#zone-status')+".textContent"),/2026/);
    await ev(find('#zone-rate-method summary')+'.focus()');
    await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    assert.equal(await ev(find('#zone-rate-method')+'.open'),true);
    await cdp('Emulation.setDeviceMetricsOverride',{width:390,height:800,deviceScaleFactor:1,mobile:true});
    assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false);
    await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:true});
    await click('#map-mode-personal'); await click('#map-device-field summary');
    assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false);
    assert.ok(await ev("document.querySelector('#map-indicator').getBoundingClientRect().height<=44"));
    await click('#map-mode-personal');
    assert.equal(await ev(find('#map-indicator')+".value"),'quality');
    assert.equal(await ev(find('#quality-legend')+'.hidden'),false,'Personal quality legend visible');
    assert.equal(await ev(find('#zone-legend')+'.hidden'),true,'Personal quality hides rate legend');
    await ev("{const r=routeLayers.canvasRenderer({padding:.1}); for (let i=0;i<2;i++){const shape=L.polyline([[46.7,8],[46.8,8.1]],{renderer:r}).addTo(map);shape.remove();routeLayers.removeCanvas(r);r._redraw();}}");
    assert.deepEqual(exceptions,[]);
    console.log('PASS two rates, historical range, zero, keyboard, mobile and preserved personal indicator.');  } finally {
    sock?.close();
    proc.kill();
    await pause(250);
    await fsAsync.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});
    api.closeAllConnections();
    api.close();
  }
})().catch(x=>{console.error(x.stack);process.exitCode=1;});














