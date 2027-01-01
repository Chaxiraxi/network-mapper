'use strict';

const routeLayers = (() => {
  const ManagedCanvas = L.Canvas.extend({
    getEvents() {
      const events = L.Canvas.prototype.getEvents.call(this);
      if (this.options.followViewport) events.move = this._scheduleViewport;
      return events;
    },
    onRemove() {
      cancelAnimationFrame(this._viewportFrame);
      this._viewportFrame = 0;
      L.Canvas.prototype.onRemove.call(this);
    },
    _scheduleViewport() {
      if (this._viewportFrame) return;
      this._viewportFrame = requestAnimationFrame(() => {
        this._viewportFrame = 0;
        this.ensureViewport();
      });
    },
    ensureViewport() {
      if (!this._map || !this._bounds || !this._ctx) return;
      const topLeft = this._map.containerPointToLayerPoint(L.point(0, 0));
      const bottomRight = topLeft.add(this._map.getSize());
      if (!this._bounds.contains(L.bounds(topLeft, bottomRight).pad(.03))) this._update();
    },
    flush() {
      if (!this._redrawRequest) return;
      L.Util.cancelAnimFrame(this._redrawRequest);
      this._redraw();
    },
    _fillStroke(ctx, layer) {
      const options = layer.options;
      const fill = options.fillColor;
      if (options.heat && layer._parts?.[0]?.length) {
        const bounds = L.bounds(layer._parts[0]);
        const size = bounds.getSize();
        ctx.save();
        ctx.clip();
        ctx.drawImage(options.heat, bounds.min.x - size.x / 4, bounds.min.y - size.y / 4, size.x * 1.5, size.y * 1.5);
        ctx.restore();
        const enabled = options.fill;
        options.fill = false;
        try { return L.Canvas.prototype._fillStroke.call(this, ctx, layer); }
        finally { options.fill = enabled; }
      }
      if (!options.hatched) return L.Canvas.prototype._fillStroke.call(this, ctx, layer);
      if (this.hatchContext !== ctx) { this.hatchContext = ctx; this.hatches = new Map(); }
      if (!this.hatches.has(fill)) {
        const tile = document.createElement('canvas');
        tile.width = tile.height = 8;
        const brush = tile.getContext('2d');
        brush.strokeStyle = fill;
        brush.lineWidth = 2;
        brush.beginPath();
        brush.moveTo(-2, 2); brush.lineTo(2, -2);
        brush.moveTo(-2, 10); brush.lineTo(10, -2);
        brush.moveTo(6, 10); brush.lineTo(10, 6);
        brush.stroke();
        if (this.hatches.size >= 16) this.hatches.clear();
        this.hatches.set(fill, ctx.createPattern(tile, 'repeat'));
      }
      options.fillColor = this.hatches.get(fill) || fill;
      try { L.Canvas.prototype._fillStroke.call(this, ctx, layer); }
      finally { options.fillColor = fill; }
    },
    _redraw() {
      // Leaflet flushes a deleted path on the next frame, which can outlive its canvas.
      if (!this._ctx) {
        this._redrawRequest = null;
        return;
      }
      L.Canvas.prototype._redraw.call(this);
    },
  });

  const canvasRenderer = options => new ManagedCanvas(options);
  const heatCache = new Map();
  function heatTile(id, samples) {
    const source = samples.get(id);
    const [z, x, y] = id.split('/').map(Number);
    if (!source || !Number.isInteger(z)) return false;
    const width = 2 ** z;
    function neighbor(dx, dy) { return samples.get([z, (x + dx + width) % width, y + dy].join('/')); }
    const points = [];
    for (const dy of [-1, 0, 1]) for (const dx of [-1, 0, 1]) {
      const values = [source];
      const horizontal = dx && neighbor(dx, 0);
      const vertical = dy && neighbor(0, dy);
      const diagonal = dx && dy && (horizontal || vertical) && neighbor(dx, dy);
      for (const item of [horizontal, vertical, diagonal]) if (item) values.push(item);
      points.push(values);
    }
    const key = JSON.stringify(points);
    if (heatCache.has(key)) return heatCache.get(key);
    const tile = document.createElement('canvas');
    tile.width = tile.height = 3;
    const brush = tile.getContext('2d');
    const pixels = brush.createImageData(3, 3);
    for (const [i, values] of points.entries()) {
      const rgba = [0, 0, 0, 0];
      for (const [color, intensity] of values) {
        const rgb = Number.parseInt(color.slice(1), 16);
        rgba[0] += rgb >> 16;
        rgba[1] += (rgb >> 8) & 255;
        rgba[2] += rgb & 255;
        rgba[3] += intensity * 255;
      }
      pixels.data.set(rgba.map(value => value / values.length), i * 4);
    }
    brush.putImageData(pixels, 0, 0);
    if (heatCache.size >= 1024) heatCache.clear();
    heatCache.set(key, tile);
    return tile;
  }
  function missingStyle(style, focused) {
    if (style === 'transparent') return {hatched:false, fillOpacity:0, opacity:focused ? 1 : 0};
    if (style === 'hatched') return {hatched:true, fillOpacity:.95};
    return {hatched:false};
  }

  function removeCanvas(renderer) {
    if (!renderer) return;
    renderer.remove();
    renderer._redrawRequest = null;
    renderer.hatches?.clear();
    renderer.hatchContext = null;
  }

  function cellShape(cell, reference, options) {
    if (cell.id.startsWith('h/')) {
      if (!Array.isArray(cell.geometry) || !cell.geometry.length) return null;
      return L.polygon(cell.geometry.map(ring => {
        const center = ring.reduce((sum, point) => sum + point[0], 0) / ring.length;
        const shift = Math.round((reference - center) / 360) * 360;
        return [ring.map(([lon, lat]) => [lat, lon + shift])];
      }), options);
    }
    const [west, south, east, north] = personalMaps.shiftBounds(cell.bounds, reference);
    return L.rectangle([[south, west], [north, east]], options);
  }

  function cellVisible(cell, view) {
    const center = (view[0] + view[2]) / 2;
    if (cell.id.startsWith('h/') && Array.isArray(cell.geometry)) {
      return cell.geometry.some(ring => {
        const xs = ring.map(point => point[0]);
        const ys = ring.map(point => point[1]);
        return personalMaps.overlaps(personalMaps.shiftBounds([Math.min(...xs), Math.min(...ys), Math.max(...xs), Math.max(...ys)], center), view);
      });
    }
    return personalMaps.overlaps(personalMaps.shiftBounds(cell.bounds, center), view);
  }
  const colorNames = ['--unknown', '--route', '--outage'];
  const widths = [4, 5, 6];
  const casingWidth = 3;
  const routePane = 'tripRoutes';
  const maxFixGapMs = 5000;

  function firstEndingAfter(intervals, time) {
    let low = 0;
    let high = intervals.length;
    while (low < high) {
      const mid = (low + high) >>> 1;
      if (intervals[mid][1] <= time) low = mid + 1;
      else high = mid;
    }
    return low;
  }

  function covers(intervals, time) {
    const interval = intervals[firstEndingAfter(intervals, time)];
    return interval && interval[0] <= time;
  }

  function interpolate(a, b, time) {
    const fraction = (time - a[0]) / (b[0] - a[0]);
    return [a[1] + (b[1] - a[1]) * fraction, a[2] + (b[2] - a[2]) * fraction];
  }

  function positionAt(points, time) {
    let low = 0;
    let high = points.length;
    while (low < high) {
      const mid = (low + high) >>> 1;
      if (points[mid][0] < time) low = mid + 1;
      else high = mid;
    }
    const next = points[low];
    if (next?.[0] === time) return [next[1], next[2]];
    const previous = points[low - 1];
    return previous && next && next[0] - previous[0] <= maxFixGapMs
      ? interpolate(previous, next, time) : null;
  }

  function routeGeometry(trip) {
    const points = [];
    let previousLongitude;
    for (const [time, lat, lon] of trip.points) {
      const unwrapped = previousLongitude === undefined ? lon : lon + 360 * Math.round((previousLongitude - lon) / 360);
      points.push([time, lat, unwrapped]);
      previousLongitude = unwrapped;
    }
    const segments = [[], [], []];
    const recoveries = new Map((trip.recoveries || []).map(recovery => [recovery.outageEnd, recovery.time]));
    const markers = trip.outages.map(([start, end]) => {
      const recoveryTime = recoveries.get(end);
      return {
        start: positionAt(points, start),
        recovery: Number.isFinite(recoveryTime) && recoveryTime >= end ? positionAt(points, recoveryTime) : null,
        recoveryTime,
        focus: null,
      };
    });
    for (let i = 1; i < points.length; i++) {
      const a = points[i - 1];
      const b = points[i];
      if (b[0] <= a[0] || b[0] - a[0] > maxFixGapMs) continue;
      const breaks = [a[0], b[0]];
      for (const intervals of [trip.observed, trip.outages]) {
        for (let j = firstEndingAfter(intervals, a[0]); j < intervals.length && intervals[j][0] < b[0]; j++) {
          const [start, end] = intervals[j];
          if (start > a[0]) breaks.push(start);
          if (end < b[0]) breaks.push(end);
        }
      }
      breaks.sort((left, right) => left - right);
      for (let j = 1; j < breaks.length; j++) {
        const start = breaks[j - 1];
        const end = breaks[j];
        if (start === end) continue;
        const midpoint = (start + end) / 2;
        const color = covers(trip.outages, midpoint) ? 2 : covers(trip.observed, midpoint) ? 1 : 0;
        segments[color].push([interpolate(a, b, start), interpolate(a, b, end)]);
        if (color === 2) {
          const marker = markers[firstEndingAfter(trip.outages, midpoint)];
          marker.focus ??= interpolate(a, b, midpoint);
        }
      }
    }
    // An interior fix is a navigation target only and never a boundary marker.
    for (const [time, latitude, longitude] of points) {
      const index = firstEndingAfter(trip.outages, time);
      if (trip.outages[index]?.[0] <= time) markers[index].focus ??= [latitude, longitude];
    }
    return {segments, markers, positions: points.map(point => [point[1], point[2]])};
  }

  function glProgram(gl) {
    const vertex = gl.createShader(gl.VERTEX_SHADER);
    const fragment = gl.createShader(gl.FRAGMENT_SHADER);
    gl.shaderSource(vertex, 'attribute vec2 point; void main() { gl_Position = vec4(point, 0.0, 1.0); }');
    gl.shaderSource(fragment, 'precision mediump float; uniform vec3 color; void main() { gl_FragColor = vec4(color, 1.0); }');
    for (const shader of [vertex, fragment]) {
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw new Error('WebGL shader unavailable');
    }
    const program = gl.createProgram();
    gl.attachShader(program, vertex);
    gl.attachShader(program, fragment);
    gl.linkProgram(program);
    gl.deleteShader(vertex);
    gl.deleteShader(fragment);
    if (!gl.getProgramParameter(program, gl.LINK_STATUS)) throw new Error('WebGL program unavailable');
    return program;
  }

  function readPalette(map, overview) {
    const style = getComputedStyle(map.getContainer());
    const names = overview ? colorNames.map(() => '--overview-route') : colorNames;
    const colors = names.map(name => style.getPropertyValue(name).trim());
    const casing = style.getPropertyValue('--route-casing').trim();
    const rgb = color => color.slice(1).match(/../g).map(value => parseInt(value, 16) / 255);
    return {colors, casing, rgb: colors.map(rgb), casingRGB: rgb(casing)};
  }

  function canvasRoute(map, geometry, overview) {
    const renderer = canvasRenderer({padding: .25, pane: routePane, followViewport:true});
    const palette = readPalette(map, overview);
    const weights = overview ? [1.4, 2.1, 2.4] : widths;
    const lines = (casing) => geometry.segments.map((segments, i) => L.polyline(segments, {
      color: casing ? palette.casing : palette.colors[i], weight: weights[i] + (casing ? (overview ? .8 : casingWidth) : 0),
      interactive: false, pane: routePane, renderer,
    }));
    const casings = lines(true);
    const strokes = lines(false);
    const layer = L.layerGroup([...casings, ...strokes]).addTo(map);
    function recolor() {
      const next = readPalette(map, overview);
      casings.forEach(line => line.setStyle({color: next.casing}));
      strokes.forEach((line, i) => line.setStyle({color: next.colors[i]}));
    }
    window.addEventListener('networkmapper-themechange', recolor);
    const detach = () => {
      window.removeEventListener('networkmapper-themechange', recolor);
      layer.remove();
      removeCanvas(renderer);
    };
    detach.update = next => {
      next.segments.forEach((segments, index) => {
        casings[index].setLatLngs(segments);
        strokes[index].setLatLngs(segments);
      });
      renderer.flush();
    };
    return detach;
  }

  function draw(map, geometry, overview = false) {
    const pane = map.getPane(routePane) || map.createPane(routePane);
    const canvas = document.createElement('canvas');
    canvas.className = 'map-gl';
    canvas.setAttribute('aria-hidden', 'true');
    const gl = canvas.getContext('webgl', {alpha: true, antialias: true});
    if (!gl) return canvasRoute(map, geometry, overview);
    let program;
    try { program = glProgram(gl); } catch { return canvasRoute(map, geometry, overview); }

    const project = source => source.segments.map(segments => segments.map(segment => segment.map(position => map.project(position, 0))));
    let projected = project(geometry);
    const buffer = gl.createBuffer();
    const point = gl.getAttribLocation(program, 'point');
    const color = gl.getUniformLocation(program, 'color');
    let animation = 0;
    let palette = readPalette(map, overview);
    const weights = overview ? [1.4, 2.1, 2.4] : widths;
    let detachFallback;
    pane.append(canvas);

    function frame() {
      animation = 0;
      const size = map.getSize();
      if (!size.x || !size.y) return;
      const ratio = Math.min(window.devicePixelRatio || 1, 2);
      const width = Math.round(size.x * ratio);
      const height = Math.round(size.y * ratio);
      if (canvas.width !== width || canvas.height !== height) {
        canvas.width = width;
        canvas.height = height;
        canvas.style.width = size.x + 'px';
        canvas.style.height = size.y + 'px';
      }
      const topLeft = map.containerPointToLayerPoint(L.point(0, 0));
      L.DomUtil.setPosition(canvas, topLeft);
      const corner = map.getPixelOrigin().add(topLeft);
      const scale = map.getZoomScale(map.getZoom(), 0);
      const visible = projected.map(segments => segments.flatMap(([a, b]) => {
        const ax = a.x * scale - corner.x;
        const ay = a.y * scale - corner.y;
        const bx = b.x * scale - corner.x;
        const by = b.y * scale - corner.y;
        if (Math.max(ax, bx) < -8 || Math.min(ax, bx) > size.x + 8 ||
            Math.max(ay, by) < -8 || Math.min(ay, by) > size.y + 8) return [];
        const length = Math.hypot(bx - ax, by - ay);
        return length ? [[ax, ay, bx, by, length]] : [];
      }));
      gl.viewport(0, 0, width, height);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.useProgram(program);
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.enableVertexAttribArray(point);
      gl.vertexAttribPointer(point, 2, gl.FLOAT, false, 0, 0);
      for (const casing of [true, false]) {
        visible.forEach((segments, index) => {
          const vertices = [];
          const radius = (weights[index] + (casing ? (overview ? .8 : casingWidth) : 0)) / 2;
          for (const [ax, ay, bx, by, length] of segments) {
            const nx = (by - ay) * radius / length;
            const ny = (ax - bx) * radius / length;
            for (const [x, y] of [[ax+nx,ay+ny],[ax-nx,ay-ny],[bx+nx,by+ny],[bx+nx,by+ny],[ax-nx,ay-ny],[bx-nx,by-ny]]) {
              vertices.push(x / size.x * 2 - 1, 1 - y / size.y * 2);
            }
          }
          gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(vertices), gl.DYNAMIC_DRAW);
          gl.uniform3fv(color, casing ? palette.casingRGB : palette.rgb[index]);
          gl.drawArrays(gl.TRIANGLES, 0, vertices.length / 2);
        });
      }
    }

    function schedule() {
      if (!animation) animation = requestAnimationFrame(frame);
    }
    function recolor() {
      palette = readPalette(map, overview);
      schedule();
    }
    function stopRendering() {
      window.removeEventListener('networkmapper-themechange', recolor);
      map.off('move zoom resize', schedule);
      cancelAnimationFrame(animation);
    }
    function fallbackOnLoss() {
      stopRendering();
      canvas.remove();
      detachFallback = canvasRoute(map, geometry, overview);
    }
    map.on('move zoom resize', schedule);
    window.addEventListener('networkmapper-themechange', recolor);
    canvas.addEventListener('webglcontextlost', fallbackOnLoss, {once: true});
    schedule();
    const detach = () => {
      stopRendering();
      canvas.removeEventListener('webglcontextlost', fallbackOnLoss);
      gl.deleteBuffer(buffer);
      gl.deleteProgram(program);
      canvas.remove();
      detachFallback?.();
      gl.getExtension('WEBGL_lose_context')?.loseContext();
    };
    detach.update = next => {
      geometry = next;
      if (detachFallback) detachFallback.update(next);
      else {
        projected = project(next);
        cancelAnimationFrame(animation);
        frame();
      }
    };
    return detach;
  }

  return {draw, routeGeometry, canvasRenderer, removeCanvas, missingStyle, cellShape, cellVisible, heatTile};
})();

