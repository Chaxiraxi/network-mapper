// Synthetic itinerary-thumbnail test: all external tiles are fulfilled by CDP.
const fs=require('node:fs'), fsp=require('node:fs/promises'), http=require('node:http');
const os=require('node:os'), path=require('node:path'), {spawn}=require('node:child_process');
const assert=require('node:assert/strict');
const web=path.resolve('server/app/web');
const png='iVBORw0KGgoAAAANSUhEUgAAAQAAAAEACAIAAADTED8xAAACwUlEQVR4nO3TMQ0AMAzAsPJHNgZ7BmYwesSSAeTJvHsga9YLYJEBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5BmANIMQJoBSDMAaQYgzQCkGYA0A5D2AWNEJTYval+qAAAAAElFTkSuQmCC';
const trip={uuid:'a1120000-0000-4000-8000-000000000001',status:'completed',startedUtcMs:1700000000000,observedMs:4000,outageMs:500,outageCount:1,points:[[0,46.75,8.05],[4000,46.8,8.1]],observed:[[0,4000]],outages:[[1000,1500]],recoveries:[]};
const groups=Array.from({length:22},(_,i)=>{const lat=20+i*.7,lon=-90+i*2;const points=i===1?[[10,179.8],[10.1,-179.8]]:[[lat,lon],[lat+.03,lon+.07]];return {id:'route-'+i,name:'Trajet fictif '+i,lastMs:1700000000000-i*1000,trips:2,forwardTrips:1,reverseTrips:1,paths:[{direction:'forward',coordinates:points}]};});
const types={'.js':'text/javascript','.css':'text/css','.html':'text/html'};
const api=http.createServer((req,res)=>{
  const url=new URL(req.url,'http://fixture');
  const send=data=>{res.setHeader('Content-Type','application/json');res.end(JSON.stringify(data));};
  switch(url.pathname){
    case '/api/v1/auth/me':return send({accountId:'synthetic',username:'demo'});
    case '/api/v1/auth/logout':res.writeHead(204).end();return;
    case '/api/v1/map/preferences':return send({indicator:'cumulative',missingStyle:'gray'});
    case '/api/v1/trips':return send({trips:[trip],nextOffset:null});
    case '/api/v1/trips/'+trip.uuid:return send(trip);
    case '/api/v1/community/settings':return send({enabled:false,eligible:false,access:false,admin:false,thresholds:{unfiltered:2,operator:2,period:2,operatorPeriod:2}});
    case '/api/v1/map/filters':return send({devices:[],operators:[],indexing:false});
    case '/api/v1/map':return send({version:1,revision:1,indexing:false,grid:'square',resolution:10,extent:null,cells:[],paths:[],pathsTruncated:false});
    case '/api/v1/itineraries':return send({groups,nextOffset:null,indexing:false,unassignedTrips:0});
    case '/api/v1/itineraries/route-0':return send({group:groups[0],paths:groups[0].paths,trips:[{...trip,direction:'forward'}],nextOffset:null});
  }
  const file=url.pathname==='/'?'index.html':url.pathname.slice('/assets/'.length);
  if(!(url.pathname==='/' || url.pathname.startsWith('/assets/')) || file.includes('/') || !fs.existsSync(path.join(web,file)))return res.writeHead(404).end();
  res.setHeader('Content-Type',types[path.extname(file)]||'text/plain');fs.createReadStream(path.join(web,file)).pipe(res);
});
const sleep=ms=>new Promise(r=>setTimeout(r,ms));
async function until(f,label,timeout=10000){for(const end=Date.now()+timeout;Date.now()<end;){const value=await f();if(value)return value;await sleep(30)}throw Error(label);}
(async()=>{
  await new Promise(r=>api.listen(0,'127.0.0.1',r));
  const profile=await fsp.mkdtemp(path.join(os.tmpdir(),'nm-thumbnails-'));
  const browser=process.env.BROWSER_PATH || path.join(process.env.LOCALAPPDATA||'','BraveSoftware/Brave-Browser/Application/brave.exe');
  const proc=spawn(browser,['--headless=new','--no-first-run','--disable-background-networking','--use-angle=swiftshader','--enable-unsafe-swiftshader','--remote-debugging-port=0','--window-size=1280,900','--user-data-dir='+profile,'about:blank'],{stdio:'ignore',windowsHide:true});let socket;
  try{
    const port=await until(async()=>{try{return (await fsp.readFile(path.join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]}catch{return false}},'browser startup');
    const target=await until(async()=>(await (await fetch(`http://127.0.0.1:${port}/json/list`)).json()).find(x=>x.type==='page'),'browser target');
    socket=new WebSocket(target.webSocketDebuggerUrl);const pending=new Map(),exceptions=[],tileURLs=[];let id=0,active=0,maxActive=0,total=0,allowTiles=false,failTiles=false,delayMs=100;
    const cdp=(method,params={})=>new Promise((resolve,reject)=>{const n=++id;pending.set(n,{resolve,reject});socket.send(JSON.stringify({id:n,method,params}));});
    socket.addEventListener('message',event=>{
      const m=JSON.parse(event.data);
      if(m.method==='Runtime.exceptionThrown')exceptions.push(m.params.exceptionDetails.exception?.description||m.params.exceptionDetails.text);
      if(m.method==='Fetch.requestPaused'){
        const tile=m.params.request.url;
        if(!/^https:\/\/tile\.openstreetmap\.org\/\d+\/\d+\/\d+\.png$/.test(tile)) {exceptions.push('Unexpected external URL');cdp('Fetch.failRequest',{requestId:m.params.requestId,errorReason:'BlockedByClient'});return;}
        if(!allowTiles){cdp('Fetch.failRequest',{requestId:m.params.requestId,errorReason:'BlockedByClient'});return;}
        total++;tileURLs.push(tile);active++;maxActive=Math.max(maxActive,active);
        setTimeout(async()=>{try{if(failTiles)await cdp('Fetch.failRequest',{requestId:m.params.requestId,errorReason:'Failed'});else await cdp('Fetch.fulfillRequest',{requestId:m.params.requestId,responseCode:200,responseHeaders:[{name:'Content-Type',value:'image/png'},{name:'Cache-Control',value:'public, max-age=3600'},{name:'Access-Control-Allow-Origin',value:'*'}],body:png});}catch{}finally{active--; }},delayMs);
      }
      if(!m.id)return;const p=pending.get(m.id);pending.delete(m.id);m.error?p.reject(Error(JSON.stringify(m.error))):p.resolve(m.result);
    });
    await new Promise(r=>socket.addEventListener('open',r,{once:true}));
    const ev=async expression=>{const r=await cdp('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.exception?.description||r.exceptionDetails.text);return r.result.value;};
    const check=(expression,label)=>until(()=>ev(expression),label),click=selector=>ev(`document.querySelector(${JSON.stringify(selector)}).click();true`);
    async function assertBackdrop(foregroundSelector) {
      const element=await ev(`(() => {
        const foreground=document.querySelector(${JSON.stringify(foregroundSelector)}), frame=foreground.parentElement;
        const background=frame.querySelector('.itinerary-tile-bg'), r=foreground.getBoundingClientRect();
        return {x:Math.round(r.left+10),y:Math.round(r.top+10),foreground:getComputedStyle(foreground).backgroundColor,
          alpha:foreground.getContext('2d').getImageData(5,5,1,1).data[3],background:!!background && getComputedStyle(background).display!=='none',frame:getComputedStyle(frame).backgroundColor};
      })()`);
      assert.equal(element.foreground,'rgba(0, 0, 0, 0)','foreground canvas must be transparent');
      assert.equal(element.alpha,0,'foreground corner must not obscure tiles');
      assert.ok(element.background && element.y>=0 && element.y<900,'tile canvas visible');
      const shot=await cdp('Page.captureScreenshot',{format:'png'});
      const pixel=await ev(`new Promise((resolve,reject)=>{const i=new Image();i.onload=()=>{const c=document.createElement('canvas');c.width=i.width;c.height=i.height;const x=c.getContext('2d');x.drawImage(i,0,0);resolve(Array.from(x.getImageData(${element.x},${element.y},1,1).data));};i.onerror=reject;i.src='data:image/png;base64,${shot.data}';})`);
      const frame=element.frame.match(/\d+/g).slice(0,3).map(Number);
      assert.ok(pixel.slice(0,3).some((v,i)=>Math.abs(v-frame[i])>5),`opaque synthetic tile must be visible; pixel=${pixel} frame=${element.frame}`);
    }
    await cdp('Runtime.enable');await cdp('Network.enable');await cdp('Fetch.enable',{patterns:[{urlPattern:'https://tile.openstreetmap.org/*',requestStage:'Request'}]});
    await cdp('Page.navigate',{url:`http://127.0.0.1:${api.address().port}/`});
    await check("Boolean(document.querySelector('#tab-itineraries'))",'initial interface');
    // Allow the unrelated initial map to finish its blocked tile attempts.
    await sleep(1000);
    await cdp('Network.clearBrowserCache');allowTiles=true;
    const projection=await ev(`(() => {
      const result=itineraryTiles.project([{direction:'forward',coordinates:[[0,179.8],[0,-179.8]]}]);
      return {delta:Math.abs(result.tracks[0].points[1][0]-result.tracks[0].points[0][0]),y:result.tracks[0].points[0][1],tiles:result.tiles.map(x=>x.url)};
    })()`);
    assert.ok(projection.delta<.01,'antimeridian uses short crossing');
    assert.equal(projection.y,.5,'equator Mercator coordinate');
    assert.ok(projection.tiles.every(x=>/^https:\/\/tile\.openstreetmap\.org\/\d+\/\d+\/\d+\.png$/.test(x)));

    // The list is hidden synchronously at creation, before the 150 ms dwell.
    await ev(`(() => {
      const target=document.querySelector('#itinerary-list');
      const observer=new MutationObserver(()=>{if(target.children.length){document.querySelector('#itineraries').hidden=true;observer.disconnect();}});
      observer.observe(target,{childList:true});
    })();true`);
    await click('#tab-itineraries');
    await check("document.querySelector('#itinerary-list').children.length===22 && document.querySelector('#itineraries').hidden",'synthetic list hidden promptly');
    await sleep(300);
    assert.equal(total,0,'hidden previews must not request tiles');
    await ev("document.querySelector('#itineraries').hidden=false;true");
    await sleep(110);
    assert.equal(total,0,'visible previews wait at least 120 ms before requesting tiles');
    await until(()=>total>0,'visible thumbnails request synthetic tiles');
    await until(()=>active===0,'tile requests settle');
    assert.ok(maxActive<=2,`at most two concurrent requests, observed ${maxActive}`);
    await check("Boolean(document.querySelector('.itinerary-tile-bg'))",'background canvas');
    assert.ok(await ev(`(() => {
      const background=document.querySelector('.itinerary-tile-bg');
      const foreground=background.parentElement.querySelector('canvas:not(.itinerary-tile-bg)');
      return background.getAttribute('aria-hidden')==='true' && foreground && background.nextElementSibling===foreground;
    })()`),'tile layer behind path and hidden from accessibility tree');
    await ev("document.querySelector('#itinerary-list li:first-child').scrollIntoView({block:'center'});true");
    await assertBackdrop('#itinerary-list li:first-child .itinerary-card canvas:not(.itinerary-tile-bg)');
    const credit=await ev("document.querySelector('#itinerary-list .itinerary-osm-credit')?.getAttribute('href')");
    assert.equal(credit,'https://www.openstreetmap.org/copyright');
    assert.ok(await ev("!document.querySelector('#itinerary-list .itinerary-osm-credit').closest('button')"));
    assert.ok(await ev("document.querySelector('#itinerary-list button').textContent.includes('Trajet fictif')"),'button has a readable accessible label');
    if (process.env.NM_CAPTURE_DIR) {
      const shot=await cdp('Page.captureScreenshot',{format:'png'});
      await fsp.writeFile(path.join(process.env.NM_CAPTURE_DIR,'v0112-synthetic-itinerary-list.png'),Buffer.from(shot.data,'base64'));
    }
    const beforeTheme=total;
    await click('#tab-settings');await click('#theme-dark');await click('#tab-itineraries');
    await check("document.documentElement.dataset.theme==='dark' && document.querySelector('#itinerary-list button')",'dark tab');
    await sleep(400);await until(()=>active===0,'dark tiles settled');
    assert.equal(total,beforeTheme,'theme and tab return reuse cached tiles');
    const transientTiles=await ev(`itineraryTiles.project(${JSON.stringify(groups.at(-1).paths)}).tiles.map(t=>t.url)`);
    const beforeFastScroll=tileURLs.length;
    await ev("document.querySelector('#itinerary-list li:last-child').scrollIntoView();true");
    await sleep(90);
    await ev("document.querySelector('#itinerary-list li:first-child').scrollIntoView();true");
    await sleep(350);await until(()=>active===0,'rapid scroll settled');
    assert.ok(!tileURLs.slice(beforeFastScroll).some(url=>transientTiles.includes(url)),'transiently visible thumbnail must not request its tiles');
    await ev("document.querySelector('#itinerary-list button').focus();true");
    assert.ok(await ev("document.activeElement===document.querySelector('#itinerary-list button')"),'keyboard can focus itinerary');
    await cdp('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    await cdp('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32,nativeVirtualKeyCode:32});
    await check("!document.querySelector('#itinerary-detail').hidden",'itinerary detail');
    await check("!document.querySelector('#itinerary-osm-credit').hidden",'detail attribution');
    await check("Boolean(document.querySelector('#itinerary-map').parentElement.querySelector('.itinerary-tile-bg'))",'detail background');
    await until(()=>active===0,'detail tiles settled');
    await ev("document.querySelector('#itinerary-map').scrollIntoView({block:'center'});true");
    await sleep(250);await until(()=>active===0,'visible detail tiles settled');
    await assertBackdrop('#itinerary-map');
    await cdp('Emulation.setDeviceMetricsOverride',{width:320,height:800,deviceScaleFactor:1,mobile:true});
    assert.equal(await ev('document.documentElement.scrollWidth>innerWidth'),false);
    await click('#itinerary-back');
    await check("document.querySelector('#itinerary-list li:last-child')",'list after detail');
    await cdp('Network.clearBrowserCache');failTiles=true;
    await ev("document.querySelector('#itinerary-list li:last-child').scrollIntoView();true");
    const beforeFailure=total;await until(()=>total>beforeFailure,'synthetic failure requested');
    await until(()=>active===0,'synthetic failures settled');
    assert.ok(await ev("document.querySelector('#itinerary-list li:last-child .itinerary-card canvas:not(.itinerary-tile-bg)').getContext('2d').getImageData(0,0,640,220).data.some(v=>v!==0)"),'path remains on tile failure');
    await ev("document.querySelector('#itinerary-list li:first-child').scrollIntoView();true");
    await sleep(200);
    failTiles=false;delayMs=600;await cdp('Network.clearBrowserCache');
    await ev("document.querySelector('#itinerary-list li:nth-last-child(2)').scrollIntoView();true");
    const beforeLogout=total;await until(()=>total>beforeLogout,'tile pending before logout');
    await click('#logout');await check("!document.querySelector('#login-form').closest('main').hidden",'logged out');
    const afterLogout=total;await sleep(800);await until(()=>active===0,'late tiles settled');
    assert.equal(total,afterLogout,'logout must not start further thumbnail requests');
    assert.ok(maxActive<=2,`at most two concurrent requests throughout, observed ${maxActive}`);
    assert.deepEqual(exceptions,[]);
    console.log('PASS synthetic tiles, hidden dwell, bounded requests, cache, Mercator, antimeridian, attribution and mobile.');
  }finally{socket?.close();proc.kill();await sleep(250);await fsp.rm(profile,{recursive:true,force:true,maxRetries:3,retryDelay:300}).catch(()=>{});api.closeAllConnections();api.close();}
})().catch(error=>{console.error(error.stack);process.exitCode=1;});
