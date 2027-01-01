'use strict';

// Purely synthetic requests; no browser, account or external service.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const source = fs.readFileSync('server/app/web/map-transport.js','utf8');
const transport = vm.runInNewContext(source+'\nmapTransport', {URLSearchParams,DOMException,AbortController});
const key = 'A'.repeat(43);
const response = (revision, cells=[{id:'cell-a'}]) => ({transportVersion:1,revision,
  tiles:[{id:'6/1/2',key,cells}]});
const pause = ms => new Promise(resolve=>setTimeout(resolve,ms));
async function until(fn,label) {
  for (let n=0;n<200;n++) { if (fn()) return; await pause(5); }
  throw Error(label);
}

(async()=>{
  const cache=transport.cache(2,10);
  cache.store('a','A',4); cache.store('b','B',4); cache.touch('a'); cache.store('c','C',4);
  assert.equal(cache.newest().map(([id])=>id).join(','),'c,a','least-recent entry evicted');
  cache.store('oversized','X',11);
  assert.equal(cache.newest().map(([id])=>id).join(','),'c,a','oversized entry must not displace cache');
  cache.store('d','D',7);
  assert.equal(cache.newest().map(([id])=>id).join(','),'d','byte budget evicts enough entries');
  cache.clear(); assert.equal(cache.newest().length,0);

  let callCount=0, resolveRequest, upstreamSignal, transformed=0;
  const shared=transport.create((_,{signal})=>{callCount++;upstreamSignal=signal;
    return new Promise(resolve=>{resolveRequest=resolve;});});
  const a=new AbortController(), b=new AbortController();
  const transform=async value=>{transformed++;return value;};
  const first=shared.read('map',new URLSearchParams('bbox=1'),a.signal,'same',undefined,transform);
  const second=shared.read('map',new URLSearchParams('bbox=1'),b.signal,'same',undefined,transform);
  await until(()=>callCount===1,'shared request starts');
  a.abort();
  await assert.rejects(first,{name:'AbortError'});
  assert.equal(upstreamSignal.aborted,false,'one remaining reader must retain fetch');
  resolveRequest(response(1));
  assert.equal((await second).cells[0].id,'cell-a');
  assert.equal(callCount,1); assert.equal(transformed,1,'shared transform runs once');

  let allAbortSignal, allStarted=false;
  const cancelAll=transport.create((_,{signal})=>{allStarted=true;allAbortSignal=signal;
    return new Promise((resolve,reject)=>signal.addEventListener('abort',()=>reject(new DOMException('cancelled','AbortError')),{once:true}));});
  const c=new AbortController(), d=new AbortController();
  const jobs=[cancelAll.read('map',new URLSearchParams(),c.signal,'x'),cancelAll.read('map',new URLSearchParams(),d.signal,'x')];
  await until(()=>allStarted,'shared cancellable request starts');
  c.abort();d.abort();
  const aborted=await Promise.allSettled(jobs);
  assert.ok(aborted.every(item=>item.status==='rejected' && item.reason.name==='AbortError'));
  assert.equal(allAbortSignal.aborted,true,'last reader must abort upstream');

  let active=0,peak=0,started=0;const releases=[];
  const limited=transport.create((_,{signal})=>{started++;active++;peak=Math.max(peak,active);
    return new Promise((resolve,reject)=>{releases.push(()=>{active--;resolve(response(1));});
      signal.addEventListener('abort',()=>{active--;reject(new DOMException('cancelled','AbortError'));},{once:true});});});
  const queued=new AbortController();
  const p1=limited.read('map',new URLSearchParams('x=1'),new AbortController().signal,'s');
  const p2=limited.read('map',new URLSearchParams('x=2'),new AbortController().signal,'s');
  const p3=limited.read('map',new URLSearchParams('x=3'),queued.signal,'s');
  const p3Settled=p3.then(()=>false,e=>e.name==='AbortError');
  await until(()=>started===2,'two concurrent requests');
  queued.abort(); assert.equal(await p3Settled,true);
  for (const release of releases.splice(0)) release();
  await Promise.all([p1,p2]);
  assert.equal(started,2);assert.equal(peak,2,'global request limit');

  let lastQuery, generation=1;
  const revisions=transport.create(async path=>{lastQuery=new URL(path,'http://synthetic').searchParams;return response(generation);});
  await revisions.read('map',new URLSearchParams(),new AbortController().signal,'scope');
  generation=2;
  await revisions.read('map',new URLSearchParams('x=2'),new AbortController().signal,'scope');
  assert.equal(lastQuery.getAll('known').length,1,'known fragments offered for revalidation');
  revisions.clear();
  await revisions.read('map',new URLSearchParams(),new AbortController().signal,'new-account');
  assert.equal(lastQuery.getAll('known').length,0,'clear must purge account cache');

  let resolveOld, oldStarted=false, freshQuery;
  const switched=transport.create((path)=>{
    const q=new URL(path,'http://synthetic').searchParams;
    if (!oldStarted) {oldStarted=true;return new Promise(resolve=>{resolveOld=resolve;});}
    freshQuery=q;return Promise.resolve(response(1,[{id:'new-account-cell'}]));
  });
  const old=switched.read('map',new URLSearchParams(),new AbortController().signal,'old-account');
  const oldResult=old.then(()=>false,e=>e.name==='AbortError');
  await until(()=>typeof resolveOld==='function','old account request starts');
  switched.clear();
  assert.equal(await oldResult,true,'account switch must cancel old readers');
  const fresh=await switched.read('map',new URLSearchParams(),new AbortController().signal,'new-account');
  resolveOld(response(1,[{id:'old-account-cell'}]));
  await pause(0);
  assert.equal(fresh.cells[0].id,'new-account-cell');
  assert.equal(freshQuery.has('known'),false,'old account fragments must not be offered');
  console.log('PASS bounded LRU, shared readers, cancellation, revision and account purge.');
})().catch(error=>{console.error(error.stack);process.exitCode=1;});
