'use strict';

const itineraryTiles = (() => {
  const width = 640, height = 220, limit = 2;
  const jobs = new Map();
  let running = 0;
  const wrap = (value, size) => ((value % size) + size) % size;

  function pump() {
    for (const [url, job] of jobs) {
      if (running >= limit) return;
      if (job.started) continue;
      if (!job.listeners.size) { jobs.delete(url); continue; }
      job.started = true;
      running++;
      const image = new Image();
      image.referrerPolicy = 'strict-origin-when-cross-origin';
      function finish(loaded) {
        image.onload = image.onerror = null;
        jobs.delete(url);
        running--;
        if (loaded) for (const listener of job.listeners) listener(image);
        job.listeners.clear();
        pump();
      }
      image.onload = () => finish(true);
      image.onerror = () => finish(false);
      image.src = url;
    }
  }

  function subscribe(url, listener) {
    if (!jobs.has(url)) jobs.set(url, {listeners:new Set(), started:false});
    const job = jobs.get(url);
    job.listeners.add(listener);
    pump();
    return () => {
      job.listeners.delete(listener);
      if (!job.started && !job.listeners.size && jobs.get(url) === job) jobs.delete(url);
    };
  }

  function project(paths, thumbnail = false) {
    let anchor;
    const tracks = [];
    for (const {direction, coordinates} of paths || []) {
      const points = [];
      let previous = anchor;
      for (const sample of coordinates || []) {
        if (!Array.isArray(sample) || !sample.every(Number.isFinite) || sample.length !== 2) continue;
        const [lat, lon] = sample;
        const latitude = Math.max(-85.05112878, Math.min(85.05112878, lat)) * Math.PI / 180;
        let x = (lon + 180) / 360;
        if (previous !== undefined) x += Math.round(previous - x);
        anchor ??= x;
        previous = x;
        points.push([x, Math.max(0, Math.min(1, (1 - Math.asinh(Math.tan(latitude)) / Math.PI) / 2))]);
      }
      if (points.length) tracks.push({direction, points});
    }
    if (!tracks.length) return null;
    const all = tracks.flatMap(track => track.points);
    const xs = all.map(point => point[0]), ys = all.map(point => point[1]);
    const midX = (Math.min(...xs) + Math.max(...xs)) / 2;
    const midY = (Math.min(...ys) + Math.max(...ys)) / 2;
    const scale = Math.min(256 * 2 ** 17, 590 / (Math.max(...xs) - Math.min(...xs)), 174 / (Math.max(...ys) - Math.min(...ys)));
    const zoom = Math.max(0, Math.floor(Math.log2(scale / (thumbnail ? 400 : 256))));
    const n = 2 ** zoom, size = scale / n;
    const ox = width / 2 - midX * scale, oy = height / 2 - midY * scale;
    const tiles = [];
    for (let y = Math.max(0, Math.floor(-oy / size)); y < Math.min(n, Math.ceil((height - oy) / size)); y++) {
      for (let x = Math.floor(-ox / size); x < Math.ceil((width - ox) / size); x++) {
        tiles.push({x:ox + x * size,y:oy + y * size,size,url:'https://tile.openstreetmap.org/' + zoom + '/' + wrap(x,n) + '/' + y + '.png'});
      }
    }
    return {tracks, scale, ox, oy, tiles};
  }

  function draw(canvas, layout) {
    const context = canvas.getContext('2d');
    if (!context) return;
    canvas.width = width;
    canvas.height = height;
    const palette = getComputedStyle(canvas);
    for (const {direction, points} of layout.tracks) {
      const reverse = direction === 'reverse';
      const tone = palette.getPropertyValue(reverse ? '--itinerary-return' : '--accent').trim();
      context.lineCap = context.lineJoin = 'round';
      context.setLineDash(reverse ? [13, 10] : []);
      context.beginPath();
      for (const [i,[x,y]] of points.entries()) {
        context[i ? 'lineTo' : 'moveTo'](layout.ox + x * layout.scale, layout.oy + y * layout.scale);
      }
      if (points.every(([x,y]) => x === points[0][0] && y === points[0][1])) {
        context.arc(layout.ox + points[0][0] * layout.scale, layout.oy + points[0][1] * layout.scale, 4, 0, 2 * Math.PI);
      }
      context.strokeStyle = palette.getPropertyValue('--surface').trim();
      context.lineWidth = 10;
      context.stroke();
      context.strokeStyle = tone;
      context.lineWidth = 5;
      context.stroke();
    }
  }

  function create() {
    const entries = new Map();
    function stop(entry) {
      clearTimeout(entry.timer);
      entry.timer = null;
      for (const detach of entry.detach) detach();
      entry.detach = [];
    }
    function start(entry) {
      if (document.hidden || !entry.canvas.isConnected || !entry.canvas.getClientRects().length || !entry.intersecting) return;
      if (entry.background.width === 0) {
        entry.background.width = width;
        entry.background.height = height;
      }
      const context = entry.background.getContext('2d');
      if (!context) return;
      for (const tile of entry.layout.tiles) {
        if (entry.loaded.has(tile)) continue;
        entry.detach.push(subscribe(tile.url, image => {
          if (!entry.intersecting || !entry.canvas.isConnected) return;
          const x = Math.round(tile.x), y = Math.round(tile.y);
          context.drawImage(image, x, y, Math.round(tile.x + tile.size) - x, Math.round(tile.y + tile.size) - y);
          entry.loaded.add(tile);
        }));
      }
    }
    const observer = typeof IntersectionObserver !== 'function' ? null : new IntersectionObserver(records => {
      for (const record of records) {
        const entry = entries.get(record.target);
        if (!entry) continue;
        stop(entry);
        entry.intersecting = record.isIntersecting && record.intersectionRatio >= .01;
        if (entry.intersecting) entry.timer = setTimeout(() => start(entry), 150);
        else {
          entry.background.width = entry.background.height = 0;
          entry.loaded.clear();
        }
      }
    }, {threshold:0.01});
    function refreshVisibility() {
      for (const entry of entries.values()) {
        stop(entry);
        if (!document.hidden && entry.intersecting) entry.timer = setTimeout(() => start(entry), 150);
      }
    }
    document.addEventListener('visibilitychange', refreshVisibility);
    function detach(canvas) {
      const entry = entries.get(canvas);
      if (!entry) return;
      stop(entry);
      observer?.unobserve(canvas);
      entry.background.remove();
      entries.delete(canvas);
    }
    return {
      draw(canvas, paths) {
        const previous = entries.get(canvas);
        const layout = previous && previous.paths === paths ? previous.layout : project(paths, canvas.id !== 'itinerary-map');
        if (!layout) { detach(canvas); return false; }
        draw(canvas, layout);
        if (previous?.paths === paths) return true;
        detach(canvas);
        let frame = canvas.parentElement;
        if (!frame.classList.contains('itinerary-preview-frame')) {
          frame = document.createElement('div');
          frame.className = 'itinerary-preview-frame';
          canvas.before(frame);
          frame.append(canvas);
        }
        const background = document.createElement('canvas');
        background.className = 'itinerary-tile-bg';
        background.setAttribute('aria-hidden','true');
        background.width = background.height = 0;
        frame.prepend(background);
        entries.set(canvas,{canvas, paths, layout, background, detach:[], loaded:new Set(), intersecting:false});
        observer?.observe(canvas);
        return true;
      },
      clear() { for (const canvas of entries.keys()) detach(canvas); },
      dispose() {
        this.clear();
        observer?.disconnect();
        document.removeEventListener('visibilitychange', refreshVisibility);
      },
      detach,
    };
  }
  return {create, project};
})();
