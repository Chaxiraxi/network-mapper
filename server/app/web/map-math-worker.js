'use strict';
importScripts('./map-math.js?v=0.11.6');
self.onmessage = ({data}) => {
  try { self.postMessage({result:NetworkMapMath.batch(data.kind, data.value)}); }
  catch { self.postMessage({failed:true}); }
};
