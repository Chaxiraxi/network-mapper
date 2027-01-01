'use strict';

// Used by map-pan-cache.cjs. Only the mouse displacements come from a real
// session. The line, time series and grid here are entirely synthetic.
const assert = require('node:assert/strict');
const {createHash} = require('node:crypto');
const zoom = 16;
const unit = 256 * 2 ** zoom;
const track = x => .53 * x;
const centers = [[0,0],[-492,-393],[-989,-653],[-413,-183],[376,225],[649,316],[196,57],[-331,-175]];
const center = [46.8, 6.2];
const x = lon => (lon / 360 + .5) * unit;
const y = lat => (.5 - Math.asinh(Math.tan(lat * Math.PI / 180)) / (2 * Math.PI)) * unit;
const location = (u,v) => [360 * (u / unit - .5), Math.atan(Math.sinh(Math.PI * (1 - 2*v/unit))) * 180/Math.PI];
const x0 = x(center[1]), y0 = y(center[0]);
const pathVersion = 'A'.repeat(43);
const parse = v => v.split(',').map(Number);
const clips = rect => {
  const [w,s,e,n] = rect;
  const left = Math.max(x(w)-x0,(y(n)-y0)/.53);
  const right = Math.min(x(e)-x0,(y(s)-y0)/.53);
  return left < right ? [left,right] : null;
};

// In this synthetic world the only geometry is the sloping line. A rectangle
// which the line misses even with a cell margin is safe for a cache hit.
function emptyBands(bounds,hex) {
  const [w,s,e,n]=bounds, l=x(w),r=x(e),t=y(n),b=y(s);
  const width=9*32, margin=hex?64:32, bands=[];
  const rect=(a,b,c,d)=>[...location(a,d),...location(c,b)];
  function add(a,b,c,d) {
    if (!clips(rect(a-margin,b-margin,c+margin,d+margin))) bands.push(rect(a,b,c,d));
  }
  for(let i=0;i<4;i++) {
    const x0=l-width+i*(r-l+2*width)/4,x1=l-width+(i+1)*(r-l+2*width)/4;
    const y0=t+i*(b-t)/4,y1=t+(i+1)*(b-t)/4;
    add(x0,t-width,x1,t);
    add(x0,b,x1,b+width);
    add(l-width,y0,l,y1);
    add(r,y0,r+width,y1);
  }
  return bands;
}

function fixture() {
  const series = [];
  let active = false;
  let delayed;
  const proofs = process.env.NM_PAN_NO_PROOFS !== '1';
  function response(params) {
    if (!active || Number(params.get('resolution')) !== zoom+3) return null;
    const grid = params.get('grid'), hex = grid==='hex';
    const bounds = parse(params.get('bbox'));
    const [w,s,e,n] = bounds;
    const partial = params.get('pathVersion') === pathVersion && params.has('pathBox');
    const regions = partial ? params.getAll('pathBox').map(parse) : [bounds];
    const cut = regions.map(clips).filter(Boolean);
    const segments = cut.map(([start,end])=>{
      const runs = [start];
      for(let pixel=Math.ceil(start/4)*4;pixel<end;pixel+=4) if(pixel>start) runs.push(pixel);
      runs.push(end);
      return {state:'observed',coordinates:runs.map(u=>location(x0+u,y0+track(u)).reverse())};
    });
    const known = new Set(params.getAll('known'));
    const groups = new Map();
    for(let col = Math.floor(x(w)/32);col<=Math.floor(x(e)/32);col++) {
      const row = Math.floor((y0+track((col+.5)*32-x0))/32);
      const p = (a,b)=>location((col+a)*32,(row+b)*32);
      const box = [...p(0,1),...p(1,0)];
      if (box[1]>=n || box[3]<=s) continue;
      const id = (hex ? 'h/' : '')+[zoom+3,col,row].join('/');
      const cell = {id, bounds:box, input:{pieces:[['trip','phone',10000,11000,1000,col%2]],incidents:[]}};
      if(hex) cell.geometry=[[p(.5,0),p(1,.25),p(1,.75),p(.5,1),p(0,.75),p(0,.25)]];
      const key = [zoom,Math.floor(col/8),Math.floor(row/8)].join('/');
      if (!groups.has(key)) groups.set(key,[]);
      groups.get(key).push(cell);
    }
    const tiles = Array.from(groups, ([id,cells])=>{
      const key = createHash('sha256').update(JSON.stringify(cells)).digest('base64url');
      return known.has(id+'.'+key)?{id,key}:{id,key,cells};
    });
    const full = clips(bounds);
    const emptyCoverage=proofs && params.get('emptyProof')==='1' ? emptyBands(bounds,hex) : undefined;
    series.push({partial,proofs:emptyCoverage?.length||0,full:full ? full[1]-full[0] : 0,
      sent:cut.reduce((sum,[a,b])=>sum+b-a,0),cells:tiles.reduce((sum,t)=>sum+(t.cells?.length||0),0)});
    return {version:1,indexing:false,grid,resolution:zoom+3,
      transportVersion:1,compute:'client',inputVersion:1,tiles,extent:null,pathVersion,emptyCoverage,
      pathCoverage:partial?regions:undefined,pathsTruncated:false,paths:segments.length?[{uuid:'trip',segments}]:[]};
  }

  // Read actual pixels. WebGL clears its drawing buffer after presentation,
  // so in that case check the route colour on the composited map instead.
  async function inspect(commit,composite) {
    const rect = map.getContainer().getBoundingClientRect();
    const panel = name => {
      const elements = Array.from(map.getPane(name)?.querySelectorAll('canvas')||[]);
      return elements.map(c=>[c.getContext('2d'),c.getBoundingClientRect(),c.width,c.height]);
    };
    const paths=panel('tripRoutes'), zones=panel('personalZones');
    if (composite) {
      const raw=Uint8Array.from(atob(composite),c=>c.charCodeAt(0));
      const img=await createImageBitmap(new Blob([raw],{type:'image/png'}));
      const surface=new OffscreenCanvas(img.width,img.height);
      const ctx=surface.getContext('2d',{willReadFrequently:true});
      ctx.drawImage(img,0,0);
      img.close();
      if (!map.getPane('tripRoutes').querySelector('canvas.map-gl')) throw Error('WebGL unavailable');
      if (paths.length===1) paths[0]=[ctx,rect,surface.width,surface.height];
    }
    const color=getComputedStyle(map.getContainer()).getPropertyValue('--overview-route').trim()
      .slice(1).match(/../g).map(v=>parseInt(v,16));
    const painted=(list,p)=>list.some(([ctx,r,w,h])=>{
      if(!ctx||!w||!h||!r.width||!r.height) return false;
      const u=Math.round((p.x+rect.x-r.x)*w/r.width),v=Math.round((p.y+rect.y-r.y)*h/r.height);
      if (u<0||v<0||u>=w||v>=h) return false;
      const d=ctx.getImageData(u-3,v-3,7,7).data;
      if (composite && list===paths) {
        for(let i=0;i<d.length;i+=4) if(color.every((v,j)=>Math.abs(v-d[i+j])<16))return true;
        return false;
      }
      return d.some((v,i)=>i%4===3&&v>0);
    });
    let tested=0,blankPath=0,blankCell=0;
    const origin=map.project([46.8,6.2],16);
    for(let i=-60;i<=60;i++) {
      const u=(Math.floor(origin.x/32)+i+.5)*32;
      const v=origin.y+(u-origin.x)*.53;
      const p=map.latLngToContainerPoint(map.unproject([u,v],16));
      if (p.x<25||p.y<25||p.x>rect.width-25||p.y>rect.height-25) continue;
      if(commit) window.visited.add(i);
      if(!window.visited.has(i))continue;
      const q=map.latLngToContainerPoint(map.unproject([u,(Math.floor(v/32)+.5)*32],16));
      tested++;
      if(!painted(paths,p))blankPath++;
      if(!painted(zones,q))blankCell++;
    }
    return {tested,blankCell,blankPath,zoom:map.getZoom(),layers:[paths.length,zones.length],
      status:document.querySelector('#map-status').textContent};
  }

  async function run({cdp,ev,pause,until,settle,images,errors}) {
    active=true;
    await cdp('Emulation.setDeviceMetricsOverride',{width:1920,height:1220,deviceScaleFactor:1,mobile:false});
    const webgl=process.env.NM_PAN_WEBGL==='1';
    // Native zoom buttons and the tooltip intentionally obscure some
    // reference points. Keep all points and hide only those overlays.
    const prepareWebGL = () => ev(`(()=>{
      const style=document.createElement('style');
      style.textContent='#map .leaflet-control-zoom,#map .leaflet-tooltip{visibility:hidden}';
      document.head.append(style);
      document.getElementById('theme-dark').click();
    })()`);
    const sample=async commit=>{
      let data='';
      if(webgl) {
        const clip=await ev(`new Promise(done=>requestAnimationFrame(()=>{
          const r=map.getContainer().getBoundingClientRect();
          done({x:Math.round(r.x+scrollX),y:Math.round(r.y+scrollY),width:r.width,height:r.height,scale:1});
        }))`);
        data=(await cdp('Page.captureScreenshot',{format:'png',clip})).data;
      }
      return ev('new Promise(resolve=>requestAnimationFrame(()=>resolve(('+
        inspect.toString()+')('+!!commit+','+JSON.stringify(data)+'))))');
    };
    const input=(type,x,y)=>cdp('Input.dispatchMouseEvent',{type,x,y,button:'left',buttons:type==='mouseReleased'?0:1,clickCount:1});
    const failures=[];
    let examined=0;
    const check=(row,label)=>{
      examined+=row.tested;
      const loading=/moving|held/.test(label) && /chargement|actualisation|aperçu|préparation/i.test(row.status);
      if(!row.tested||row.blankCell||row.blankPath||row.layers[0]!==1||row.layers[1]!==1||row.zoom!==zoom||loading)
        failures.push({label,...row});
    };
    for (const mode of ['hex','square','heat']){
      if (webgl) await prepareWebGL();
      series.length=0;
      await ev(`(()=>{
        map.options.inertia=false;
        const s=document.querySelector('#map-representation');
        s.value='${mode}';s.dispatchEvent(new Event('change',{bubbles:true}));
        map.setView([${center}],${zoom},{animate:false,reset:true});
        window.visited=new Set();
      })()`);
      await until(()=>series.length,'first diagonal response');
      await settle();
      const [w,h,mx,my] = await ev(`(()=>{
        const r=map.getContainer().getBoundingClientRect();
        return [map.getSize().x,map.getSize().y,r.left+r.width/2,r.top+r.height/2];
      })()`);
      check(await sample(true),mode+'/A');
      const steps=[];
      for (let i=1;i<centers.length;i++){
        const start=centers[i-1],end=centers[i];
        const dx=end[0]-start[0],dy=end[1]-start[1];
        const a=mx+dx/2,b=my+dy/2;
        const previous=series.length,prevImages=images.length;
        const jobs=await ev('batches.length');
        await input('mousePressed',a,b);
        const reverse=[3,6,7].includes(i);
        const name=mode+'/'+String.fromCharCode(65+i);
        for(let j=1;j<=18;j++){
          await input('mouseMoved',a-dx*j/18,b-dy*j/18);
          if (reverse) check(await sample(false),name+'/moving-'+j);
          else await pause(14);
        }
        // A held drag may outlive the debounce. A moveend is still required for I/O.
        await pause(260);
        const preview=await sample(false);
        if (reverse) check(preview,name+'/held');
        assert.equal(series.length,previous,name+' API during drag');
        assert.equal(await ev('batches.length'),jobs,name+' Worker during drag');
        // Stop the first new request at the server. Cached pixels must survive
        // the release, the idle delay and a slow response on a new strip.
        let release;
        if(i===1) delayed=new Promise(resolve=>{release=resolve;});
        try {
          await input('mouseReleased',a-dx,b-dy);
          if (delayed) {
            await until(()=>series.length>previous,'delayed request');
            await pause(220);
            check(await sample(false),name+'/waiting');
          }
        } finally {
          release?.();
          delayed=undefined;
        }
        await settle();
        const point=await ev(`(()=>{const p=map.project(map.getCenter()).subtract(map.project([${center}]));
          return [p.x,p.y]})()`);
        assert.ok(Math.abs(point[0]-end[0])<4 && Math.abs(point[1]-end[1])<4, name+' drift '+point+' vs '+end);
        check(await sample(true),name+'/settled');
        steps.push({api:series.length-previous,images:images.length-prevImages,workers:await ev('batches.length')-jobs});
      }
      const sum=key=>Math.round(series.reduce((a,b)=>a+b[key],0));
      console.log(JSON.stringify({mode,webgl,w,h,steps,api:series.length,partial:series.filter(r=>r.partial).length,
        routePixels:sum('sent'),withoutReuse:sum('full'),cells:sum('cells'),proofs:sum('proofs'),
        missing:failures.filter(x=>x.label.startsWith(mode)).length}));
      assert.ok(steps.every(s=>s.api<=1),mode+' repeated requests');
      assert.ok(series.some(s=>s.partial)&&sum('sent')<sum('full'),mode+' path bands');
      if (proofs) {
        assert.ok(sum('proofs')>0,mode+' unused proof option');
        assert.ok(steps.slice(-2).every(s=>!s.api&&!s.workers),mode+' certified returns G and H');
      } else {
        assert.ok(steps.slice(-2).every(s=>s.api===1),mode+' missing coverage must be requested');
      }
      // Each representation starts with a fresh client. Square and heat share the same grid cache.
      if(mode!=='heat'){
        await ev('window.fixturePassEnded=true;true');
        await cdp('Page.reload',{ignoreCache:true});
        await until(async () => {
          try {
            return await ev("!window.fixturePassEnded && document.readyState==='complete'");
          } catch (error) {
            if (!/context.*(?:destroyed|not found)|cannot find context|target navigated/i.test(error.message)) throw error;
            return false;
          }
        }, 'new document after '+mode);
        await settle();
      }
    }
    assert.deepEqual(errors,[]);
    assert.deepEqual(failures,[],'expected every visited cell and path to be visible before mouseup');
    console.log('PASS diagonal drags, held mouse, delayed response, visible cell and path pairs:',examined);
  }
  return {response,run,activate:()=>{active=true;},allowReply:()=>delayed};
}
module.exports=fixture;
