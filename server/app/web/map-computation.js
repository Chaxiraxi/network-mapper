'use strict';

const mapComputation = (() => {
  const pending = [];
  const running = new Set();
  const abortError = () => new DOMException('Calcul annulé', 'AbortError');
  let idle, idleTimer;

  function releaseIdle() {
    clearTimeout(idleTimer);
    idle?.terminate();
    idle = null;
  }

  function drain() {
    while (running.size < 2 && pending.length) {
      const job = pending.shift();
      if (!job.signal.aborted) {
        running.add(job);
        job.start();
      } else job.cancel();
    }
  }

  function clear() {
    releaseIdle();
    for (const job of pending.splice(0)) job.cancel();
    for (const job of [...running]) job.cancel();
  }

  function compute(kind, value, signal) {
    return new Promise((resolve, reject) => {
      let worker, done = false;
      function finish(callback, result, keepWorker = false) {
        if (done) return;
        done = true;
        signal.removeEventListener('abort', job.cancel);
        running.delete(job);
        const index = pending.indexOf(job);
        if (index !== -1) pending.splice(index, 1);
        if (worker) {
          worker.onmessage = worker.onerror = worker.onmessageerror = null;
          if (keepWorker && !idle) {
            idle = worker;
            idleTimer = setTimeout(releaseIdle, 30000);
          } else worker.terminate();
        }
        callback(result);
        drain();
      }
      function fallback() {
        if (signal.aborted) { job.cancel(); return; }
        releaseIdle();
        try { finish(resolve, NetworkMapMath.batch(kind, value)); }
        catch (error) { finish(reject, error); }
      }
      const job = {
        signal,
        cancel() { finish(reject, abortError()); },
        start() {
          try {
            if (idle) {
              worker = idle;
              idle = null;
              clearTimeout(idleTimer);
            } else worker = new Worker('./assets/map-math-worker.js?v=0.11.6');
            worker.onmessage = event => {
              if (event.data?.failed || !('result' in (event.data || {}))) { fallback(); return; }
              finish(resolve, event.data.result, true);
            };
            worker.onerror = event => { event.preventDefault(); fallback(); };
            worker.onmessageerror = fallback;
            worker.postMessage({kind, value});
          } catch { fallback(); }
        },
      };
      if (signal.aborted) { job.cancel(); return; }
      signal.addEventListener('abort', job.cancel, {once:true});
      pending.push(job);
      drain();
    });
  }
  return {compute, clear};
})();
