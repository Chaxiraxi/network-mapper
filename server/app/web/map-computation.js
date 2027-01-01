'use strict';

const mapComputation = (() => {
  function abortError() { return new DOMException('Calcul annulé', 'AbortError'); }
  function compute(kind, value, signal) {
    return new Promise((resolve, reject) => {
      if (signal.aborted) { reject(abortError()); return; }
      let worker, done = false;
      function cleanup() {
        if (done) return false;
        done = true;
        signal.removeEventListener('abort', abort);
        worker?.terminate();
        return true;
      }
      function abort() { if (cleanup()) reject(abortError()); }
      function fallback() {
        if (!cleanup()) return;
        if (signal.aborted) { reject(abortError()); return; }
        try { resolve(NetworkMapMath.batch(kind, value)); } catch (error) { reject(error); }
      }
      try {
        worker = new Worker('./assets/map-math-worker.js?v=0.11.5-2');
        signal.addEventListener('abort', abort, {once:true});
        worker.onmessage = event => {
          if (event.data?.failed || !('result' in (event.data || {}))) { fallback(); return; }
          if (cleanup()) resolve(event.data.result);
        };
        worker.onerror = event => { event.preventDefault(); fallback(); };
        worker.onmessageerror = fallback;
        worker.postMessage({kind, value});
      } catch { fallback(); }
    });
  }
  return {compute};
})();
