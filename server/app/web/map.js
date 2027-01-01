'use strict';

const routeLayers = (() => {
  const colors = ['#6d7c88', '#126f9f', '#c94446'];
  const rgb = [[.43, .49, .53], [.07, .44, .62], [.79, .27, .27]];
  const widths = [3, 5, 6];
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

  function routeGeometry(trip) {
    const points = [];
    let previousLongitude;
    for (const [time, lat, lon] of trip.points) {
      const unwrapped = previousLongitude === undefined ? lon : lon + 360 * Math.round((previousLongitude - lon) / 360);
      points.push([time, lat, unwrapped]);
      previousLongitude = unwrapped;
    }
    const segments = [[], [], []];
    const markers = new Array(trip.outages.length);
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
          const index = firstEndingAfter(trip.outages, midpoint);
          if (!markers[index]) markers[index] = interpolate(a, b, midpoint);
        }
      }
    }
    // A single valid GPS fix can locate an outage without implying a path to the next fix.
    for (const [time, latitude, longitude] of points) {
      const index = firstEndingAfter(trip.outages, time);
      if (trip.outages[index]?.[0] <= time && !markers[index]) markers[index] = [latitude, longitude];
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

  function draw(map, geometry) {
    const fallback = () => {
      const renderer = L.canvas({padding: .25});
      const layer = L.layerGroup(geometry.segments.map((segments, i) =>
        L.polyline(segments, {color: colors[i], weight: widths[i], interactive: false, renderer}))).addTo(map);
      return () => { layer.remove(); renderer.remove(); };
    };
    const canvas = document.createElement('canvas');
    canvas.className = 'map-gl';
    canvas.setAttribute('aria-hidden', 'true');
    const gl = canvas.getContext('webgl', {alpha: true, antialias: true});
    if (!gl) return fallback();
    let program;
    try { program = glProgram(gl); } catch { return fallback(); }

    const projected = geometry.segments.map(segments => segments.map(segment => segment.map(position => map.project(position, 0))));
    const buffer = gl.createBuffer();
    const point = gl.getAttribLocation(program, 'point');
    const color = gl.getUniformLocation(program, 'color');
    let animation = 0;
    let detachFallback;
    map.getContainer().append(canvas);

    function frame() {
      animation = 0;
      const size = map.getSize();
      if (!size.x || !size.y) return;
      const ratio = Math.min(window.devicePixelRatio || 1, 2);
      const width = Math.round(size.x * ratio);
      const height = Math.round(size.y * ratio);
      if (canvas.width !== width) canvas.width = width;
      if (canvas.height !== height) canvas.height = height;
      const scale = map.getZoomScale(map.getZoom(), 0);
      const corner = map.project(map.getCenter(), map.getZoom()).subtract(size.divideBy(2));
      gl.viewport(0, 0, width, height);
      gl.clearColor(0, 0, 0, 0);
      gl.clear(gl.COLOR_BUFFER_BIT);
      gl.useProgram(program);
      gl.bindBuffer(gl.ARRAY_BUFFER, buffer);
      gl.enableVertexAttribArray(point);
      gl.vertexAttribPointer(point, 2, gl.FLOAT, false, 0, 0);
      projected.forEach((segments, index) => {
        const vertices = [];
        for (const [a, b] of segments) {
          const ax = a.x * scale - corner.x;
          const ay = a.y * scale - corner.y;
          const bx = b.x * scale - corner.x;
          const by = b.y * scale - corner.y;
          if (Math.max(ax, bx) < -8 || Math.min(ax, bx) > size.x + 8 ||
              Math.max(ay, by) < -8 || Math.min(ay, by) > size.y + 8) continue;
          const length = Math.hypot(bx - ax, by - ay);
          if (!length) continue;
          const radius = widths[index] / 2;
          const nx = (by - ay) * radius / length;
          const ny = (ax - bx) * radius / length;
          for (const [x, y] of [[ax+nx,ay+ny],[ax-nx,ay-ny],[bx+nx,by+ny],[bx+nx,by+ny],[ax-nx,ay-ny],[bx-nx,by-ny]]) {
            vertices.push(x / size.x * 2 - 1, 1 - y / size.y * 2);
          }
        }
        gl.bufferData(gl.ARRAY_BUFFER, new Float32Array(vertices), gl.DYNAMIC_DRAW);
        gl.uniform3fv(color, rgb[index]);
        gl.drawArrays(gl.TRIANGLES, 0, vertices.length / 2);
      });
    }
    function schedule() {
      if (!animation) animation = requestAnimationFrame(frame);
    }
    map.on('move zoom resize', schedule);
    canvas.addEventListener('webglcontextlost', () => {
      map.off('move zoom resize', schedule);
      cancelAnimationFrame(animation);
      canvas.remove();
      detachFallback = fallback();
    }, {once: true});
    schedule();
    return () => {
      map.off('move zoom resize', schedule);
      cancelAnimationFrame(animation);
      gl.deleteBuffer(buffer);
      gl.deleteProgram(program);
      canvas.remove();
      detachFallback?.();
    };
  }

  return {draw, routeGeometry};
})();
