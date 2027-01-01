'use strict';

const mapTransport = (() => {
  const queued = [];
  let active = 0;
  const aborted = () => new DOMException('Requête annulée', 'AbortError');

  function bytes(value) {
    if (typeof value === 'string') return 24 + value.length * 2;
    if (!value || typeof value !== 'object') return 8;
    if (Array.isArray(value)) return 24 + value.reduce((size, item) => size + 8 + bytes(item), 0);
    return Object.entries(value).reduce((size, [key, item]) => size + 24 + bytes(key) + bytes(item), 32);
  }

  function cache(maxEntries, maxBytes) {
    const entries = new Map();
    let weight = 0;
    function remove(key) {
      const item = entries.get(key);
      if (item && entries.delete(key)) weight -= item.weight;
    }
    function store(key, value, cost = bytes(value)) {
      remove(key);
      if (cost > maxBytes) return;
      entries.set(key, {value, weight: cost});
      weight += cost;
      while (entries.size > maxEntries || weight > maxBytes) remove(entries.keys().next().value);
    }
    return {
      store,
      touch(key) {
        const item = entries.get(key);
        if (item) store(key, item.value, item.weight);
      },
      newest() { return Array.from(entries, ([key, item]) => [key, item.value]).reverse(); },
      clear() { entries.clear(); weight = 0; },
    };
  }

  function coalesce() {
    const running = new Map();
    return {
      clear() {
        for (const item of running.values()) item.controller.abort();
        running.clear();
      },
      read(key, signal, task) {
        if (signal?.aborted) return Promise.reject(aborted());
        let item = running.get(key);
        if (!item || item.controller.signal.aborted) {
          const controller = new AbortController();
          item = {controller, readers: 0};
          running.set(key, item);
          item.promise = Promise.resolve().then(() => {
            if (controller.signal.aborted) throw aborted();
            return task(controller.signal);
          }).finally(() => {
            if (running.get(key) === item) running.delete(key);
          });
        }
        item.readers++;
        return new Promise((resolve, reject) => {
          let subscribed = true;
          function finish(callback, value) {
            if (!subscribed) return;
            subscribed = false;
            signal?.removeEventListener('abort', cancel);
            item.controller.signal.removeEventListener('abort', cancel);
            if (--item.readers === 0 && running.get(key) === item) item.controller.abort();
            callback(value);
          }
          const cancel = () => finish(reject, aborted());
          signal?.addEventListener('abort', cancel, {once: true});
          item.controller.signal.addEventListener('abort', cancel, {once: true});
          item.promise.then(value => finish(resolve, value), error => finish(reject, error));
        });
      },
    };
  }

  function drain() {
    while (active < 2 && queued.length) {
      const item = queued.shift();
      item.signal?.removeEventListener('abort', item.cancel);
      if (item.signal?.aborted) { item.cancel(); continue; }
      active++;
      Promise.resolve().then(item.task).then(item.resolve, item.reject).finally(() => {
        active--;
        drain();
      });
    }
  }

  function schedule(task, signal) {
    return new Promise((resolve, reject) => {
      const item = {task, signal, resolve, reject, cancel() {
        const index = queued.indexOf(item);
        if (index !== -1) queued.splice(index, 1);
        reject(aborted());
      }};
      if (signal?.aborted) { item.cancel(); return; }
      signal?.addEventListener('abort', item.cancel, {once:true});
      queued.push(item);
      drain();
    });
  }

  function create(api) {
    const memory = cache(96, 8 * 1024 * 1024);
    const projected = cache(96, 8 * 1024 * 1024);
    const pending = coalesce();
    let generation = 0;
    let mapIdentity;
    function clear() { pending.clear(); memory.clear(); projected.clear(); generation++; mapIdentity = undefined; }

    function read(path, params, signal, scope, sanitize, transform) {
      const search = new URLSearchParams(params);
      search.sort();
      const key = JSON.stringify([path, scope, search.toString(), Boolean(transform)]);
      return pending.read(key, signal, taskSignal => schedule(async () => {
        const {value, fragments} = await fetchTiles(path, search, taskSignal, scope, sanitize);
        const project = fragments && (run => projectFragments(value, fragments, scope, taskSignal, run));
        return transform ? transform(value, taskSignal, project) : value;
      }, taskSignal));
    }

    async function projectFragments(value, fragments, scope, signal, run) {
      const identity = JSON.stringify([value.cacheScope, value.revision]);
      const stored = new Map(projected.newest());
      const missing = [];
      const ordered = [];
      for (const tile of fragments.values()) {
        const key = JSON.stringify([identity, scope, value.inputVersion, tile.id, tile.key]);
        const cells = !value.indexing ? stored.get(key) : null;
        if (cells) {
          projected.touch(key);
          ordered.push({cells});
        } else {
          ordered.push({key, tile, offset:missing.length});
          missing.push(...tile.cells);
        }
      }
      const computed = missing.length ? await run(missing) : [];
      if (signal.aborted) throw aborted();
      if (!Array.isArray(computed) || computed.length !== missing.length
          || computed.some((cell, index) => cell?.id !== missing[index].id)) {
        throw new Error('Résultat du calcul cartographique invalide.');
      }
      return ordered.flatMap(item => {
        if (item.cells) return item.cells;
        const cells = computed.slice(item.offset, item.offset + item.tile.cells.length);
        if (!value.indexing && identity === mapIdentity) projected.store(item.key, cells);
        return cells;
      });
    }

    async function fetchTiles(path, query, signal, scope, sanitize = cell => cell) {
      const epoch = generation;
      query.set('transport','tiles');
      const offered = new Map();
      for (const [, tile] of memory.newest()) {
        if (tile.scope !== scope) continue;
        offered.set(tile.id, tile);
        query.append('known', tile.id + '.' + tile.key);
        if (offered.size === 64) break;
      }
      async function request(allowKnown) {
        const answer = await api(path + '?' + query, {signal});
        if (epoch !== generation || signal.aborted) throw aborted();
        if (answer?.transportVersion === undefined) return {value:answer};
        if (answer.transportVersion !== 1 || !Array.isArray(answer.tiles) || answer.tiles.length > 64) {
          throw new Error('Format des zones incompatible.');
        }
        const cells = new Map();
        const accepted = new Map();
        for (const tile of answer.tiles) {
          if (typeof tile?.id !== 'string' || !/^\d{1,2}\/\d+\/\d+$/.test(tile.id)
              || typeof tile.key !== 'string' || !/^[A-Za-z0-9_-]{43}$/.test(tile.key) || accepted.has(tile.id)) {
            throw new Error('Fragment cartographique invalide.');
          }
          let fragment;
          if (Array.isArray(tile.cells)) {
            const contents = tile.cells.map(sanitize);
            fragment = {scope, id:tile.id, key:tile.key, cells:contents, weight:bytes(contents) + bytes(scope) + 200};
          }
          else {
            const previous = allowKnown && offered.get(tile.id);
            if (!previous || previous.key !== tile.key) {
              if (!allowKnown) throw new Error('Fragment cartographique manquant.');
              query.delete('known');
              return request(false);
            }
            fragment = previous;
          }
          accepted.set(tile.id, fragment);
          for (const cell of fragment.cells) {
            if (typeof cell?.id !== 'string' || cells.has(cell.id)) throw new Error('Cellule cartographique dupliquée ou invalide.');
            cells.set(cell.id, cell);
          }
        }
        if (!answer.indexing) {
          const identity = JSON.stringify([answer.cacheScope, answer.revision]);
          if (answer.revision !== undefined && identity !== mapIdentity) {
            memory.clear();
            projected.clear();
            mapIdentity = identity;
          }
          for (const tile of accepted.values()) {
            const id = scope + '|' + tile.id;
            memory.store(id, tile, tile.weight);
          }
        }
        const {tiles, ...metadata} = answer;
        return {value:{...metadata, cells:Array.from(cells.values())}, fragments:accepted};
      }
      return request(offered.size > 0);
    }
    return {read, clear};
  }
  return {create, cache};
})();
