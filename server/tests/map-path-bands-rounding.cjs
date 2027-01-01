'use strict';

// Synthetic viewport and paths only. OSM requests are fulfilled locally by the
// parent harness; the validator mirrors the API's projected-area requirement.
const assert = require('node:assert/strict');
const makeDiagonal = require('./map-pan-diagonal.cjs');
const withProofs=process.env.NM_PATHBOX_PROOFS === '1';
if (!withProofs) process.env.NM_PAN_NO_PROOFS = '1';
const source = makeDiagonal();
const seen = [];
let forceError = false;

const x = lon => (lon + 180) / 360;
const y = lat => (1 - Math.asinh(Math.tan(lat * Math.PI / 180)) / Math.PI) / 2;
function validBox(bounds, box) {
  const [w,s,e,n] = bounds, [a,b,c,d] = box;
  return x(a) < x(c) && y(d) < y(b)
    && x(a) >= x(w)-1e-12 && x(c) <= x(e)+1e-12
    && y(d) >= y(n)-1e-12 && y(b) <= y(s)+1e-12;
}
function fixture() {
  const response = params => {
    const bounds=(params.get('bbox') || '').split(',').map(Number);
    const bands=params.getAll('pathBox').map(value=>value.split(',').map(Number));
    const invalid=bands.some(box=>!validBox(bounds,box));
    const injected=forceError && bands.length>0 && !invalid;
    if (injected) forceError=false;
    const row={bounds,bands,invalid,injected,proofs:0};
    seen.push(row);
    if (invalid || injected) return {fixtureStatus:400,error:'bande de tracés hors emprise'};
    const answer=source.response(params);
    row.proofs=answer?.emptyCoverage?.length || 0;
    return answer;
  };
  async function run({cdp,ev,pause,until,settle,errors}) {
    const regressionBox=[6.184003308881075,46.79349247684805,6.207199052441867,46.80274672393465];
    assert.equal(validBox(regressionBox,[6.189796880353242,46.79349247684805,6.189796880353244,46.80274672393465]),false,
      'a band that collapses after projection is invalid');
    const lonPerPixel=360/(256*2**16);
    assert.equal(validBox(regressionBox,[6.19,46.794,6.19+lonPerPixel*.01,46.795]),true,
      'a real 0.01-pixel band remains meaningful');
    source.activate();
    await cdp('Emulation.setDeviceMetricsOverride',{width:1280,height:900,deviceScaleFactor:1,mobile:false});
    await ev("{const e=document.querySelector('#map-representation');e.value='square';e.dispatchEvent(new Event('change',{bubbles:true}));map.getContainer().style.width='887px';map.invalidateSize({animate:false});map.setView([46.8,6.2],16,{animate:false,reset:true});true;}");
    await settle();
    if (!await ev("document.querySelector('#map-show-paths').checked")) {
      await ev("document.querySelector('#map-show-paths').click()");
      await settle();
    }
    const size=await ev('({x:map.getSize().x,y:map.getSize().y})');
    assert.ok(Math.abs(size.x-887)<=4 && Math.abs(size.y-502)<=4,'expected reproduction viewport '+JSON.stringify(size));
    const move=async (dx,dy)=>{
      await ev(`{const p=map.project([46.8,6.2],16).add([${dx},${dy}]);map.setView(map.unproject(p,16),16,{animate:false,reset:true});true;}`);
      await settle();
      await pause(300);
      if (process.env.NM_PATHBOX_DEBUG === '1') console.log('move',dx,dy,await ev("({center:map.getCenter(),status:document.querySelector('#map-status').textContent,paths:document.querySelector('#map-show-paths').checked})"),seen.length);
    };
    for (const offset of [[-270,160],[270,-160],[0,0]]) await move(...offset);
    if (withProofs) {
      for (const offset of [[-492,-393],[-989,-653],[-413,-183],[376,225],[649,316],[196,57],[-331,-175]]) await move(...offset);
      assert.ok(seen.some(request=>request.proofs>0),'empty-region proofs must be active');
    }
    assert.ok(seen.some(request=>request.bands.length),'the zigzag must exercise partial paths: '+JSON.stringify(seen));
    assert.equal(seen.filter(request=>request.invalid).length,0,'client emitted collapsed or out-of-view band');
    if (withProofs) {
      assert.deepEqual(errors,[]);
      console.log('PASS 1280x900 zigzag with certified empty regions and valid path bands');
      return;
    }
    const before=seen.length;
    forceError=true;
    await move(-450,200);
    await until(()=>seen.slice(before).some(request=>request.injected),'targeted 400 fixture');
    await until(()=>seen.slice(before).some((request,index,all)=>index>0 && all[index-1].injected && request.bands.length===0),'full-path retry');
    await pause(400);
    const replay=seen.slice(before), at=replay.findIndex(request=>request.injected);
    assert.equal(replay.filter(request=>request.injected).length,1,'only one forced failure');
    assert.equal(replay[at+1].bands.length,0,'fallback must omit all bands');
    assert.equal(replay.length,at+2,'the rejected request must cause exactly one retry');
    assert.equal(replay.filter(request=>request.invalid).length,0,'fallback must not emit invalid bands');
    assert.ok(await ev("map.getPane('tripRoutes').querySelectorAll('canvas').length>0"),'route layer remains available after fallback');
    assert.equal(await ev("/erreur|indisponible/i.test(document.querySelector('#map-status').textContent)"),false,'fallback finishes without an error');
    // Two disjoint cached views leave a real 0.05-pixel gap even with both
    // 32-pixel margins. Returning halfway must request this narrow strip.
    const separation=size.x+64+.05;
    await move(5000,2650);
    await move(5000+separation,2650);
    const tinyStart=seen.length;
    await move(5000+separation/2,2650);
    const tiny=seen.slice(tinyStart).flatMap(request=>request.bands)
      .map(box=>Math.min((x(box[2])-x(box[0]))*256*2**16,(y(box[1])-y(box[3]))*256*2**16))
      .filter(width=>width>0 && width<1);
    assert.ok(tiny.length,'a real subpixel gap must still be requested: '+JSON.stringify(seen.slice(tinyStart)));
    assert.equal(seen.filter(request=>request.invalid).length,0,'subpixel coverage must remain projectable');
    assert.deepEqual(errors,[]);
    console.log('PASS 1280x900 zigzag, noncollapsed subpixel coverage and one bounded 400 fallback');
  }
  return {response,run,allowReply:()=>undefined};
}
module.exports=fixture;
