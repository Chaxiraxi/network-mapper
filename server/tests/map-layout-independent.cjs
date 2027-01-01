'use strict';

// No real account or network: the fixture deliberately holds and reorders
// responses so that layout and stale-result behaviour are reproducible.
const fs = require('node:fs/promises');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {spawn} = require('node:child_process');
const assert = require('node:assert/strict');
const web = path.resolve('server/app/web');
const browser = process.env.BROWSER_PATH || path.join(process.env.LOCALAPPDATA || '',
  'BraveSoftware/Brave-Browser/Application/brave.exe');
const bounds = [7.9, 46.5, 8.45, 47.1];
const cellId = '9/267/180';
const held = [];
let slowStarted = 0, compareRequests = 0, communityEnabled = true, lastMode = '';
let versionCalls = 0, revision = 1, personalRequests = 0, currentUser = 'demo', holdVersion = false, releaseVersion, scopeLetter = 'A', indexFailures = 0, versionError = false;
let releaseInitialAuth, initialAuthHeld = false;
const personalQueries = [];
const delay = ms => new Promise(resolve => setTimeout(resolve, ms));
async function until(fn, label, timeout = 12000) {
  for (const stop = Date.now()+timeout; Date.now()<stop;) {
    const value = await fn(); if (value) return value; await delay(40);
  }
  throw Error(label);
}
function summary(operator) {
  const noReference = operator === 'none';
  const delta = operator === 'slow' ? 81 : operator === 'fast' ? -13 : 12;
  return {observedMs:operator==='long'?100000000000000:10000,outageMs:operator==='long'?99999999999999:3000,comparableMs:noReference?0:6000,
    comparableOutageMs:noReference?0:2820,expectedOutageMs:noReference?null:2100,
    excessOutageMs:noReference?null:delta*60,excessPoints:noReference?null:delta,
    excessMinutesPerHour:noReference?null:delta*.6,coverage:noReference?0:.6,
    referenceRate:noReference?null:.35,referenceMeanTripRate:noReference?null:.5,
    comparisonInput:{comparableMs:noReference?0:6000,comparableOutageMs:noReference?0:2100+delta*60},
    lowReliability:false,nonComparableMs:4000,unknownOperatorMs:0,withoutMatchingContextMs:0,
    diagnosticDetails:{rate:.3,meanTripRate:.5,trips:3,affectedTrips:2,outageCount:2},
    quality:{score:42,partial:false},hypothesis:null,otherOperators:[]};
}
const server = http.createServer(async (req,res) => {
  const u = new URL(req.url,'http://fixture');
  const send = value => { if (!res.destroyed) { res.setHeader('Content-Type','application/json'); res.end(JSON.stringify(value)); } };
  switch (u.pathname) {
    case '/api/v1/auth/me':
      if (process.env.NM_LAYOUT_AUTH_DELAY === '1' && !initialAuthHeld) {
        initialAuthHeld=true;
        await new Promise(resolve=>{ releaseInitialAuth=resolve; });
      }
      return send({accountId:'fictional-'+currentUser,username:currentUser,mapPreferences:{indicator:'cumulative',missingStyle:'gray'}});
    case '/api/v1/auth/logout': currentUser=''; return send({});
    case '/api/v1/auth/login': {
      let body='';req.on('data',chunk=>body+=chunk);req.on('end',()=>{currentUser=JSON.parse(body).username;send({accountId:'fictional-'+currentUser,username:currentUser,mapPreferences:{indicator:'cumulative',missingStyle:'gray'}});});return;
    }
    case '/api/v1/auth/registration': return send({mode:'closed'});
    case '/api/v1/trips': return send({trips:[],nextOffset:null});
    case '/api/v1/community/settings': return send({enabled:communityEnabled,eligible:true,access:communityEnabled,admin:false,
      participation:communityEnabled?'active':'off',thresholds:{unfiltered:1,operator:1,period:1,operatorPeriod:1}});
    case '/api/v1/map/filters': return send({devices:[{id:'phone-a',label:'A'},{id:'phone-b',label:'B'}],operators:[],indexing:false});
    case '/api/v1/map/preferences': return send({indicator:'cumulative',missingStyle:'gray'});
    case '/api/v1/map/version': {
      versionCalls++;
      if (versionError) { res.statusCode=500; return send({error:'Erreur de version synthétique'}); }
      const value={revision,indexing:false,pendingTrips:0,indexFailures,cacheScope:(currentUser==='bob'?'B':scopeLetter).repeat(22)};
      if (holdVersion) { releaseVersion=()=>send(value); return; }
      return send(value);
    }
    case '/api/v1/community/map/filters': return send({operators:[]});
    case '/api/v1/map': {
      personalRequests++;
      personalQueries.push({resolution:u.searchParams.get('resolution'),bbox:u.searchParams.get('bbox'),extent:u.searchParams.get('includeExtent')});
      if (process.env.NM_LAYOUT_GRAPH === '1') {
        const down=currentUser==='bob'?2000:500;
        const pieces=Array.from({length:25},(_,index)=>{
          const day=(index*7)%25+1, start=Date.UTC(2026,9,day,8);
          return [['trip-'+day,'device-a',start,start+4000-down,4000-down,0],['trip-'+day,'device-a',start+4000-down,start+4000,down,1]];
        }).flat();
        return send({version:1,revision,indexing:false,pendingTrips:0,indexFailures,cacheScope:(currentUser==='bob'?'B':scopeLetter).repeat(22),resolution:+u.searchParams.get('resolution'),extent:bounds,
          compute:'client',inputVersion:1,transportVersion:1,tiles:[{id:'7/125/88',key:'A'.repeat(43),cells:[{id:cellId,bounds,
            input:{pieces,incidents:[],labels:[['device-a',currentUser==='bob'?'Téléphone B':'Téléphone A']],metrics:[],quality:false,incidentsComplete:true}}]}],paths:[],pathsTruncated:false});
      }
      return send({version:1,revision,indexing:false,resolution:+u.searchParams.get('resolution'),extent:bounds,
        cells:[{id:cellId,bounds,observedMs:10000,outageMs:1000,trips:2,affectedTrips:1,devices:1,rate:.1,meanTripRate:.5}],paths:[],pathsTruncated:false});
    }
    case '/api/v1/compare/filters': return send({devices:[{id:'phone-a',label:'A'},{id:'phone-b',label:'B'}],
      operators:['slow','fast','none','long','empty','error'].map(id=>({id,label:id})),communityAccess:communityEnabled});
    case '/api/v1/compare/map': {
      compareRequests++;
      lastMode = u.searchParams.get('mode');
      const operator = u.searchParams.get('operator') || '';
      const respond = () => {
        if (!communityEnabled && u.searchParams.get('mode')==='community') { res.statusCode=403; return send({error:'Retrait synthétique'}); }
        if (operator === 'error') { res.statusCode=500; return send({error:'Erreur synthétique'}); }
        const value = summary(operator);
        return send({grid:'square',compute:'client',inputVersion:1,resolution:+u.searchParams.get('resolution'),summary:value,
          cells:operator==='empty'?[]:[{id:cellId,bounds,...value}],threshold:1});
      };
      if (operator === 'slow') { slowStarted++; held.push(respond); return; }
      return respond();
    }
  }
  const name = u.pathname === '/' ? 'index.html' : u.pathname.startsWith('/assets/') ? u.pathname.slice(8) : '';
  if (!name || name.includes('/')) { res.writeHead(404).end(); return; }
  try {
    const data = await fs.readFile(path.join(web,name));
    const type = name.endsWith('.js')?'text/javascript':name.endsWith('.css')?'text/css':'text/html';
    res.writeHead(200,{'Content-Type':type}).end(data);
  } catch { res.writeHead(404).end(); }
});

(async () => {
  await new Promise(resolve => server.listen(0,'127.0.0.1',resolve));
  const profile = await fs.mkdtemp(path.join(os.tmpdir(),'nm-layout-'));
  const proc = spawn(browser,['--headless=new','--no-first-run','--disable-background-networking',
    '--use-angle=swiftshader','--enable-unsafe-swiftshader','--remote-debugging-port=0',
    '--window-size=1920,1000','--user-data-dir='+profile,'about:blank'],{stdio:'ignore',windowsHide:true});
  let sock;
  try {
    const port = await until(async()=>{try{return (await fs.readFile(path.join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return null}},'browser');
    const target = await until(async()=>(await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find(x=>x.type==='page'),'target');
    sock = new WebSocket(target.webSocketDebuggerUrl); const pending = new Map(); let seq=0;
    sock.addEventListener('message',e=>{const m=JSON.parse(e.data);if(!m.id)return;const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(Error(m.error.message)):p.resolve(m.result)});
    await new Promise(resolve=>sock.addEventListener('open',resolve,{once:true}));
    const cdp = (method,params={})=>new Promise((resolve,reject)=>{const id=++seq;pending.set(id,{resolve,reject});sock.send(JSON.stringify({id,method,params}));});
    const ev = async expression=>{const r=await cdp('Runtime.evaluate',{expression,awaitPromise:true,returnByValue:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.exception?.description||r.exceptionDetails.text);return r.result.value;};
    const check = (expr,label)=>until(()=>ev(expr),label);
    const set = (selector,value)=>ev(`{const e=document.querySelector(${JSON.stringify(selector)});e.value=${JSON.stringify(value)};e.dispatchEvent(new Event('change',{bubbles:true}));true}`);
    const rect = ()=>ev(`(()=>{const r=document.querySelector('#map').getBoundingClientRect();return {top:r.top,height:r.height,scroll:scrollY}})()`);
    const sameRect=(a,b,label)=>{assert.ok(Math.abs(a.top-b.top)<=1 && Math.abs(a.height-b.height)<=1 && a.scroll===b.scroll,`${label}: ${JSON.stringify({a,b})}`);};
    await cdp('Runtime.enable'); await cdp('Network.enable');
    await cdp('Network.setBlockedURLs',{urls:['https://tile.openstreetmap.org/*']});
    await cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:1000,deviceScaleFactor:1,mobile:false});
    await cdp('Page.navigate',{url:`http://127.0.0.1:${server.address().port}/`});
    if (process.env.NM_LAYOUT_AUTH_DELAY === '1') {
      await until(()=>typeof releaseInitialAuth==='function','initial authentication request held');
      assert.equal(await ev("document.querySelector('#workspace').hidden"),true,'workspace remains hidden until authentication');
      releaseInitialAuth();
    }
    await check(`(()=>{const w=document.querySelector('#workspace'),b=document.querySelector('#map-mode-compare'),f=document.querySelector('#map-filters');
      return w && !w.hidden && b && !b.hidden && b.getClientRects().length>0 && f && f.getBoundingClientRect().width>0;})()`,
      'comparison and map filters visibly laid out');
    if (process.env.NM_LAYOUT_GRAPH === '1') {
      await check("!document.querySelector('#zone-select').disabled && document.querySelector('#zone-select').options.length>1",'personal map');
      await set('#zone-select',cellId);
      await check("document.querySelectorAll('#zone-personal-chart li').length===12",'first page');
      await ev("document.querySelector('#zone-personal-chart details').open=true;true");
      assert.ok(await ev("document.querySelector('#zone-personal-chart li').getBoundingClientRect().height>0"),'chart rows must be visible');
      assert.equal(await ev("document.querySelector('#zone-personal-chart time').dateTime"),'2026-10-25T08:00:00.000Z');
      assert.equal(await ev("document.querySelector('#zone-personal-chart progress').value"),500);
      const next="document.querySelector('#zone-personal-chart button[aria-label=\\\"Page suivante des trajets\\\"]')";
      const previous="document.querySelector('#zone-personal-chart button[aria-label=\\\"Page précédente des trajets\\\"]')";
      assert.equal(await ev(previous+".getAttribute('aria-disabled')"),'true','first page has no predecessor');
      await ev(next+'.click();true');
      assert.equal(await ev("document.querySelectorAll('#zone-personal-chart li').length"),12);
      assert.equal(await ev("document.querySelector('#zone-personal-chart time').dateTime"),'2026-10-13T08:00:00.000Z');
      await ev(next+'.click();true');
      assert.equal(await ev("document.querySelectorAll('#zone-personal-chart li').length"),1);
      assert.equal(await ev("document.querySelector('#zone-personal-chart time').dateTime"),'2026-10-01T08:00:00.000Z');
      assert.match(await ev("document.querySelector('#zone-personal-chart [role=status]').textContent"),/25 à 25 sur 25/);
      assert.equal(await ev(next+".getAttribute('aria-disabled')"),'true','last page has no successor');
      await ev(previous+'.click();true');
      assert.equal(await ev("document.querySelectorAll('#zone-personal-chart li').length"),12);
      const baseline=personalRequests;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>versionCalls===1,'same version checked');
      await delay(250);
      assert.equal(personalRequests,baseline,'unchanged version must reuse measurements');
      scopeLetter='C';
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>versionCalls===2 && personalRequests===baseline+1,'changed process scope reloaded');
      await check("!document.querySelector('#zone-select').disabled",'scope reload completed');
      await delay(250);
      const scopeRequests=personalQueries.slice(baseline);
      assert.equal(scopeRequests.length,2,'scope reinitialization uses initial view and one fitted view');
      assert.equal(new Set(scopeRequests.map(q=>q.resolution+'|'+q.bbox)).size,2,'scope reinitialization must not repeat an identical viewport');
      revision=2;
      let versionsBefore=versionCalls, mapsBefore=personalRequests;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>versionCalls>versionsBefore && personalRequests>mapsBefore,'changed revision reloaded');
      await check("!document.querySelector('#zone-select').disabled",'revision reload completed');
      await delay(250);
      assert.equal(versionCalls,versionsBefore+1,'one version request per revision change');
      assert.equal(personalRequests,mapsBefore+1,'one map request per revision change');
      indexFailures=1;
      versionsBefore=versionCalls;mapsBefore=personalRequests;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>versionCalls>versionsBefore && personalRequests>mapsBefore,'index failure reloaded');
      await check("!document.querySelector('#zone-select').disabled",'index state reload completed');
      await delay(250);
      assert.equal(versionCalls,versionsBefore+1,'one version request per index-state change');
      assert.equal(personalRequests,mapsBefore+1,'one map request per index-state change');
      versionError=true;
      const beforeFailure=versionCalls, beforeErrorMap=personalRequests;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>versionCalls>beforeFailure,'version error requested');
      await check("document.querySelector('#map-status').textContent.includes('Erreur')",'version error shown');
      assert.equal(await ev("document.querySelector('#zone-personal-chart').textContent.trim()"),'','version error must purge prior graph');
      assert.equal(personalRequests,beforeErrorMap,'failed version check must not silently reuse or reload');
      versionError=false;
      mapsBefore=personalRequests;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>personalRequests>mapsBefore,'retry after error reloads');
      await check("!document.querySelector('#zone-select').disabled",'retry completed');
      await delay(250);
      assert.equal(personalRequests,mapsBefore+1,'one map request on retry');
      holdVersion=true;
      await ev("document.dispatchEvent(new Event('visibilitychange'));true");
      await until(()=>typeof releaseVersion==='function','held version check');
      await ev("document.querySelector('#logout').click();true");
      await check("!document.querySelector('#login-form').closest('main').hidden",'logged out');
      await ev("document.querySelector('#login-user').value='bob';document.querySelector('#login-pass').value='synthetic';document.querySelector('#login-form').requestSubmit();true");
      await check("!document.querySelector('#account-content').hidden",'second account');
      await check("!document.querySelector('#zone-select').disabled && document.querySelector('#zone-select').options.length>1",'second account map');
      await set('#zone-select',cellId);
      await check("document.querySelector('#zone-personal-chart progress')?.value===2000",'second account graph');
      releaseVersion(); holdVersion=false;
      await delay(250);
      assert.equal(await ev("document.querySelector('#zone-personal-chart progress')?.value"),2000,'old version reply must not restore prior account');
      assert.match(await ev("document.querySelector('#zone-devices').textContent"),/Téléphone B/);
      console.log('PASS unsorted 25-trip pagination, private version revalidation and account isolation.');
      return;
    }
    const desktopFilters=await ev(`(()=>{const f=document.querySelector('#map-filters');
      const ids=['#map-device-field','#map-show-paths-field','#map-indicator-field','#map-representation','#map-operator','#map-period'];
      return {width:f.getBoundingClientRect().width,panel:f.closest('.map-panel').getBoundingClientRect().width,columns:getComputedStyle(f).gridTemplateColumns.split(' ').length,
        tops:ids.map(id=>document.querySelector(id).closest('label, #map-device-filter').getBoundingClientRect().top)};})()`);
    if (process.env.NM_LAYOUT_DEBUG === '1') console.log('desktop filters',desktopFilters);
    assert.ok(desktopFilters.width>=1100,'exercise a panel around 1134 px');
    assert.equal(desktopFilters.columns,6,'wide filters must have six columns');
    assert.ok(Math.max(...desktopFilters.tops)-Math.min(...desktopFilters.tops)<=1,'wide filters must align');
    await ev("document.querySelector('#map-mode-compare').click();true");
    await check("document.querySelector('#compare-operator').options.length>=6",'comparison filters');
    await check("document.querySelector('#compare-summary-metrics dd')",'initial summary');
    const compareLayout=await ev(`(()=>{const f=document.querySelector('#compare-filters');
      const visible=[...f.children].filter(e=>!e.hidden && getComputedStyle(e).display!=='none');
      return {width:f.getBoundingClientRect().width,panel:f.closest('.map-panel').getBoundingClientRect().width,columns:getComputedStyle(f).gridTemplateColumns.split(' ').length,
        tops:visible.map(e=>e.getBoundingClientRect().top)};})()`);
    if (process.env.NM_LAYOUT_DEBUG === '1') console.log('comparison filters',compareLayout);
    assert.ok(compareLayout.panel>=1130,'exercise a comparison panel near 1134 px');
    assert.equal(compareLayout.columns,6,'wide comparison filters must have six columns');
    assert.ok(Math.max(...compareLayout.tops)-Math.min(...compareLayout.tops)<=1,'wide comparison filters must align');
    await delay(100);
    const base = await rect();
    const before = slowStarted;
    await set('#compare-operator','slow');
    await until(()=>slowStarted>before,'held comparison request');
    await delay(50);
    sameRect(base,await rect(),'pending summary');
    const pendingText=await ev("document.querySelector('#compare-summary-metrics').textContent");
    assert.ok(pendingText.trim(),'loading summary must retain placeholders');
    assert.equal(await ev("document.querySelector('#compare-summary').getAttribute('aria-busy')"),'true');
    assert.equal(await ev("document.querySelectorAll('#compare-summary-metrics dd').length"),4,'four stable summary values');
    assert.ok(await ev("[...document.querySelectorAll('#compare-summary-metrics dd')].every(e=>e.textContent==='—')"),'pending values are placeholders');
    await ev('map.panBy([80,0],{animate:false});true');
    await until(()=>slowStarted>before+1,'held response after pan');
    sameRect(base,await rect(),'pan with pending data');
    await ev('map.setZoom(map.getZoom()+1,{animate:false});true');
    await until(()=>slowStarted>before+2,'held response after zoom');
    sameRect(base,await rect(),'zoom with pending data');
    await set('#compare-operator','fast');
    await check("document.querySelector('#compare-summary-secondary').textContent.includes('−13')",'new result');
    sameRect(base,await rect(),'updated summary');
    for (const release of held.splice(0)) release();
    await delay(250);
    assert.equal(await ev("document.querySelector('#compare-summary-secondary').textContent.includes('+81')"),false,'stale result');
    sameRect(base,await rect(),'late response');
    await ev(`mapComputation.clear();window.__layoutWorker=window.Worker;window.Worker=class {
      postMessage(data){this.data=data;window.__layoutPending=this;} terminate(){}
    };true`);
    await set('#compare-operator','none');
    await check('Boolean(window.__layoutPending)','held Worker calculation');
    assert.equal(await ev("document.querySelector('#compare-summary').getAttribute('aria-busy')"),'true');
    assert.ok(await ev("[...document.querySelectorAll('#compare-summary-metrics dd')].every(e=>e.textContent==='—')"),'Worker pending values are placeholders');
    sameRect(base,await rect(),'pending Worker');
    await ev(`{const w=window.__layoutPending;w.onmessage({data:{result:NetworkMapMath.batch(w.data.kind,w.data.value)}});mapComputation.clear();window.Worker=window.__layoutWorker;true}`);
    await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",'Worker completed');
    sameRect(base,await rect(),'completed Worker');
    await set('#compare-operator','long');
    await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",'long values');
    assert.equal(await ev("document.querySelector('#compare-summary-metrics').textContent.includes('3 s sur 10 s')"),false,'long values replace the previous result');
    sameRect(base,await rect(),'long values');
    await set('#compare-operator','none');
    await check("document.querySelector('#compare-summary-metrics').textContent.includes('Non calculable')",'no reference');
    sameRect(base,await rect(),'missing reference');
    await set('#compare-reference-device','');
    await check("document.querySelector('#compare-summary-metrics').textContent.includes('Coupures observées')",'no selected reference');
    assert.equal(await ev("document.querySelector('#compare-summary-metrics').textContent.includes('Temps comparable')"),false);
    sameRect(base,await rect(),'unselected reference');
    await set('#compare-operator','error');
    await check("document.querySelector('#map-status').textContent.includes('Erreur')",'error state');
    assert.equal(await ev("document.querySelector('#compare-summary').getAttribute('aria-busy')"),'false','error cannot leave loading indefinitely');
    sameRect(base,await rect(),'error');
    const beforeEmpty=compareRequests;
    await set('#compare-operator','empty');
    await until(()=>compareRequests>beforeEmpty,'empty request');
    await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",'empty resolved');
    sameRect(base,await rect(),'empty');
    await ev('window.scrollTo(0,160);true');
    const scrolled=await rect(), beforeScrolled=slowStarted;
    await set('#compare-operator','slow');
    await until(()=>slowStarted>beforeScrolled,'scrolled delayed request');
    await ev('map.panBy([64,0],{animate:false});true');
    await until(()=>slowStarted>beforeScrolled+1,'scrolled pan request');
    sameRect(scrolled,await rect(),'scrolled pan');
    await ev('map.setZoom(map.getZoom()+1,{animate:false});true');
    await until(()=>slowStarted>beforeScrolled+2,'scrolled zoom request');
    sameRect(scrolled,await rect(),'scrolled zoom');
    await set('#compare-operator','fast');
    await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",'scrolled update');
    for (const release of held.splice(0)) release();
    sameRect(scrolled,await rect(),'scrolled update');
    await ev('window.scrollTo(0,0);true');
    for (const theme of ['dark','light']) {
      await cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]});
      await check(`document.documentElement.dataset.theme===${JSON.stringify(theme)}`,`${theme} theme`);
      sameRect(base,await rect(),`${theme} theme`);
    }
    for (const width of [1920,1280,768,390,320]) {
      await cdp('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:width<600});
      await set('#compare-operator','fast');
      await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",`settled ${width}`);
      assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false,`horizontal overflow ${width}`);
      const beforeWidth=await rect(), beforeRequest=slowStarted;
      await set('#compare-operator','slow');
      await until(()=>slowStarted>beforeRequest,`loading ${width}`);
      sameRect(beforeWidth,await rect(),`pending ${width}`);
      await set('#compare-operator','fast');
      await check("document.querySelector('#compare-summary').getAttribute('aria-busy')==='false'",`updated ${width}`);
      sameRect(beforeWidth,await rect(),`updated ${width}`);
      for (const release of held.splice(0)) release();
      for (const theme of ['dark','light']) {
        await cdp('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:theme}]});
        await check(`document.documentElement.dataset.theme===${JSON.stringify(theme)}`,`${theme} ${width}`);
        sameRect(beforeWidth,await rect(),`${theme} ${width}`);
        if (process.env.NM_CAPTURE_DIR) {
          const screenshot=await cdp('Page.captureScreenshot',{format:'png'});
          await fs.writeFile(path.join(process.env.NM_CAPTURE_DIR,`layout-${width}-${theme}.png`),Buffer.from(screenshot.data,'base64'));
        }
      }
    }
    await cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:1000,deviceScaleFactor:1,mobile:false});
    await set('#compare-reference','community');
    const beforeRevoke=slowStarted;
    await set('#compare-operator','slow');
    await until(()=>slowStarted>beforeRevoke,'request before revocation');
    assert.equal(lastMode,'community','held request must actually use community reference');
    communityEnabled=false;
    for (const release of held.splice(0)) release();
    await check("document.querySelector('#map-mode-community').hidden",'revoked community access');
    assert.equal(await ev("document.querySelector('#compare-summary-metrics').textContent.includes('+81')"),false,'revoked data must not appear');
    await check("document.querySelector('#compare-summary').getAttribute('aria-busy')!=='true'",'revocation must stop loading')
      .catch(async error=>{console.error('REVOKE_STATE',await ev(`(()=>{const e=document.querySelector('#compare-summary');return {visible:!!e.offsetParent, busy:e.getAttribute('aria-busy'), title:document.querySelector('#map-title').textContent, text:e.textContent}})()`));throw error;});
    console.log('PASS comparison summary layout, held/stale/error/empty states and responsive widths.');
  } finally {
    sock?.close(); proc.kill(); server.closeAllConnections(); server.close(); await delay(250);
    await fs.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});
  }
})().catch(error=>{console.error(error.stack);process.exitCode=1;});
