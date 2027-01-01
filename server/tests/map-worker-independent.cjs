'use strict';

// A local, synthetic fixture exercises the real browser Worker and its
// synchronous fallback. It never contacts the NUC or external services.
const assert = require('node:assert/strict');
const fs = require('node:fs/promises');
const http = require('node:http');
const os = require('node:os');
const path = require('node:path');
const {spawn} = require('node:child_process');

const browser = process.env.BROWSER_PATH || path.join(process.env.LOCALAPPDATA || '',
  'BraveSoftware/Brave-Browser/Application/brave.exe');
const root = path.resolve('server/app/web');
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
async function until(fn, label, timeout = 20000) {
  for (const end = Date.now() + timeout; Date.now() < end;) {
    const value = await fn();
    if (value) return value;
    await sleep(50);
  }
  throw Error(label);
}

(async () => {
  const server = http.createServer(async (request, response) => {
    const pathname = new URL(request.url, 'http://fixture').pathname;
    if (pathname === '/') {
      response.writeHead(200, {'Content-Type':'text/html'}).end(
        '<!doctype html><script src="/assets/map-math.js"></script><script src="/assets/map-computation.js"></script>');
      return;
    }
    if (!/^\/assets\/(map-math|map-math-worker|map-computation)\.js$/.test(pathname)) {
      response.writeHead(404).end(); return;
    }
    try {
      const body = await fs.readFile(path.join(root, path.basename(pathname)));
      response.writeHead(200, {'Content-Type':'text/javascript'}).end(body);
    } catch { response.writeHead(404).end(); }
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  const profile = await fs.mkdtemp(path.join(os.tmpdir(), 'nm-worker-'));
  const proc = spawn(browser, ['--headless=new', '--no-first-run', '--disable-background-networking',
    '--remote-debugging-port=0', '--user-data-dir='+profile, 'about:blank'], {stdio:'ignore', windowsHide:true});
  let socket;
  try {
    const port = await until(async () => {
      try { return (await fs.readFile(path.join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0]; }
      catch { return null; }
    }, 'browser start');
    const target = await until(async () => (await (await fetch(`http://127.0.0.1:${port}/json/list`)).json())
      .find(item => item.type === 'page'), 'browser target');
    socket = new WebSocket(target.webSocketDebuggerUrl);
    const pending = new Map(); let sequence = 0;
    socket.addEventListener('message', event => {
      const message = JSON.parse(event.data);
      if (!message.id) return;
      const entry = pending.get(message.id); pending.delete(message.id);
      message.error ? entry.reject(Error(message.error.message)) : entry.resolve(message.result);
    });
    await new Promise(resolve => socket.addEventListener('open', resolve, {once:true}));
    const cdp = (method, params={}) => new Promise((resolve, reject) => {
      const id = ++sequence; pending.set(id, {resolve,reject}); socket.send(JSON.stringify({id,method,params}));
    });
    const evaluate = async expression => {
      const result = await cdp('Runtime.evaluate', {expression, awaitPromise:true, returnByValue:true});
      if (result.exceptionDetails) throw Error(result.exceptionDetails.exception?.description || result.exceptionDetails.text);
      return result.result.value;
    };
    await cdp('Runtime.enable');
    await cdp('Page.navigate', {url:`http://127.0.0.1:${server.address().port}/`});
    await until(() => evaluate("typeof mapComputation === 'object'"), 'math module');
    const results = await evaluate(`(async () => {
      const payload=[{id:'synthetic',input:{quality:false,incidentsComplete:true,incidents:[],
        pieces:[['a','phone',0,10000,10000,1],['b','phone',0,90000,90000,0]]}}];
      const Original=window.Worker; let started=0,terminated=0;
      window.Worker=class extends Original {
        constructor(...args){super(...args);started++;}
        terminate(){terminated++;return super.terminate();}
      };
      const active=await mapComputation.compute('zone',payload,new AbortController().signal);
      const reused=await mapComputation.compute('zone',payload,new AbortController().signal);
      const retainedBeforeClear=terminated===0;
      mapComputation.clear();
      window.Worker=undefined;
      const absent=await mapComputation.compute('zone',payload,new AbortController().signal);
      let failed=0;
      window.Worker=class { postMessage(){queueMicrotask(()=>{failed++;this.onerror({preventDefault(){}})});} terminate(){} };
      const fallback=await mapComputation.compute('zone',payload,new AbortController().signal);
      let late;
      window.Worker=class {postMessage(){late=this;} terminate(){} };
      const cancel=new AbortController();
      const promise=mapComputation.compute('zone',payload,cancel.signal).then(()=>false,e=>e.name==='AbortError');
      const stale=late.onmessage;
      cancel.abort();
      stale({data:{result:[{id:'stale'}]}});
      const aborted=await promise;
      mapComputation.clear();
      const pooled=[];let poolStarted=0,poolTerminated=0;
      window.Worker=class {
        constructor(){poolStarted++;}
        postMessage(data){this.data=data;pooled.push(this);}
        terminate(){poolTerminated++;}
      };
      const a=mapComputation.compute('zone',payload,new AbortController().signal);
      const b=mapComputation.compute('zone',payload,new AbortController().signal);
      const queued=new AbortController();
      const c=mapComputation.compute('zone',payload,queued.signal).then(()=>false,e=>e.name==='AbortError');
      const concurrent=poolStarted;
      queued.abort();
      for(const worker of pooled) worker.onmessage({data:{result:NetworkMapMath.batch(worker.data.kind,worker.data.value)}});
      await Promise.all([a,b]);
      const queuedAborted=await c;
      mapComputation.clear();
      window.Worker=Original;
      return {active,reused,absent,fallback,started,terminated,retainedBeforeClear,failed,aborted,concurrent,queuedAborted,poolTerminated};
    })()`);
    assert.equal(results.started, 1, 'a real Worker must be created');
    assert.equal(results.retainedBeforeClear, true, 'the idle Worker must remain reusable');
    assert.equal(results.terminated, 1, 'clearing the pool must terminate its Worker');
    assert.equal(results.failed, 1, 'failure must happen after posting work');
    assert.equal(results.aborted, true, 'late response must not replace cancellation');
    assert.equal(results.concurrent, 2, 'at most two Workers may run');
    assert.equal(results.queuedAborted, true, 'queued cancellation must settle');
    assert.equal(results.poolTerminated, 2, 'clear must release both pooled Workers');
    assert.deepEqual(results.active, results.absent);
    assert.deepEqual(results.active, results.reused);
    assert.deepEqual(results.active, results.fallback);
    assert.equal(results.active[0].rate, .1);
    assert.equal(results.active[0].meanTripRate, .5);
    console.log('PASS real Worker, no Worker, in-flight failure and cancelled late response.');
  } finally {
    socket?.close(); proc.kill(); server.close();
    await sleep(250);
    await fs.rm(profile, {recursive:true, force:true, maxRetries:3, retryDelay:300}).catch(() => {});
  }
})().catch(error => { console.error(error.stack); process.exitCode = 1; });
