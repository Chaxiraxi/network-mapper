'use strict';

const mapTransport = (() => {
  const queued = [];
  let active = 0;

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
        reject(new DOMException('Requête annulée', 'AbortError'));
      }};
      if (signal?.aborted) { item.cancel(); return; }
      signal?.addEventListener('abort', item.cancel, {once:true});
      queued.push(item);
      drain();
    });
  }

  function create(api) {
    const memory = new Map();
    let generation = 0;
    function clear() { memory.clear(); generation++; }

    async function read(path, params, signal, scope, sanitize = cell => cell) {
      const epoch = generation;
      const query = new URLSearchParams(params);
      query.set('transport','tiles');
      const offered = new Map();
      for (const tile of Array.from(memory.values()).reverse()) {
        if (tile.scope !== scope) continue;
        offered.set(tile.id, tile);
        query.append('known', tile.id + '.' + tile.key);
        if (offered.size === 64) break;
      }
      async function request(allowKnown) {
        const answer = await schedule(() => api(path + '?' + query, {signal}), signal);
        if (epoch !== generation || signal.aborted) throw new DOMException('Requête annulée', 'AbortError');
        if (answer?.transportVersion === undefined) return answer;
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
          let contents;
          if (Array.isArray(tile.cells)) contents = tile.cells.map(sanitize);
          else {
            const previous = allowKnown && offered.get(tile.id);
            if (!previous || previous.key !== tile.key) {
              if (!allowKnown) throw new Error('Fragment cartographique manquant.');
              query.delete('known');
              return request(false);
            }
            contents = previous.cells;
          }
          const weight = contents.reduce((sum, cell) => sum + 1 + (cell?.input?.pieces?.length || 0)
            + (cell?.input?.incidents?.length || 0) + (cell?.input?.metrics?.length || 0), 0);
          accepted.set(tile.id, {scope, id:tile.id, key:tile.key, cells:contents, weight});
          for (const cell of contents) {
            if (typeof cell?.id !== 'string' || cells.has(cell.id)) throw new Error('Cellule cartographique dupliquée ou invalide.');
            cells.set(cell.id, cell);
          }
        }
        if (!answer.indexing) {
          let count = Array.from(memory.values()).reduce((sum, tile) => sum + tile.weight, 0);
          for (const tile of accepted.values()) {
            const id = scope + '|' + tile.id;
            count -= memory.get(id)?.weight || 0;
            memory.delete(id);
            memory.set(id, tile);
            count += tile.weight;
            while (memory.size > 96 || count > 32768) {
              const oldest = memory.keys().next().value;
              count -= memory.get(oldest).weight;
              memory.delete(oldest);
            }
          }
        }
        const {tiles, ...metadata} = answer;
        return {...metadata, cells:Array.from(cells.values())};
      }
      return request(offered.size > 0);
    }
    return {read, clear};
  }
  return {create};
})();
