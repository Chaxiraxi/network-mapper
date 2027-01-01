package main

import (
	"container/list"
	"context"
	"database/sql"
	"encoding/json"
	"sync"
	"time"
)

const (
	sharedMapCacheEntries    = 64
	sharedMapCacheBytes      = 16 << 20
	sharedMapCacheEntryBytes = 1 << 20
	sharedMapCacheAge        = 2 * time.Minute
)

// The key is private to the process and is not a transport validator. Only
// data already selected for publication may be inserted in this cache.
type sharedMapCacheKey struct {
	databaseVersion, localChanges    int64
	generation                       uint64
	account, view, device, reference string
	operator, grid                   string
	box                              mapBox
	hasBox                           bool
	resolution                       int
	from, to, day                    int64
	adaptive, exact, explicitPeriod  bool
	quality, transport, compute      bool
	thresholds                       communityThresholds
}

func newSharedMapCacheKey(q mapQuery, account, view, reference string,
	thresholds communityThresholds, explicitPeriod bool, utcDay int64) sharedMapCacheKey {
	key := sharedMapCacheKey{account: account, view: view, device: q.device, reference: reference,
		operator: q.operator, grid: q.grid, resolution: q.resolution, from: q.from, to: q.to, day: utcDay,
		adaptive: q.adaptive, exact: q.exact, explicitPeriod: explicitPeriod, quality: q.quality,
		transport: q.transport != nil, thresholds: thresholds}
	if q.bbox != nil {
		key.box, key.hasBox = *q.bbox, true
	}
	if q.transport != nil {
		key.compute = q.transport.compute
	}
	return key
}

// Capture both changes made by the service connection and writes committed
// by another SQLite connection. The counters are never returned to clients.
func (key *sharedMapCacheKey) readSnapshotVersion(ctx context.Context, tx *sql.Tx) error {
	return tx.QueryRowContext(ctx, `SELECT data_version,total_changes() FROM pragma_data_version`).
		Scan(&key.databaseVersion, &key.localChanges)
}

type sharedMapCacheEntry struct {
	key     sharedMapCacheKey
	payload compressedMapResponse
	expires time.Time
}

type sharedMapCache struct {
	mu         sync.Mutex
	order      list.List
	byKey      map[sharedMapCacheKey]*list.Element
	bytes      int
	maxEntries int
	maxBytes   int
}

func newSharedMapCache(maxEntries, maxBytes int) *sharedMapCache {
	return &sharedMapCache{byKey: make(map[sharedMapCacheKey]*list.Element),
		maxEntries: maxEntries, maxBytes: maxBytes}
}

func (c *sharedMapCache) evict(item *list.Element) {
	entry := item.Value.(sharedMapCacheEntry)
	delete(c.byKey, entry.key)
	c.bytes -= len(entry.payload)
	c.order.Remove(item)
}

func (c *sharedMapCache) get(key sharedMapCacheKey, now time.Time) (compressedMapResponse, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	item := c.byKey[key]
	if item == nil {
		return nil, false
	}
	entry := item.Value.(sharedMapCacheEntry)
	if !now.Before(entry.expires) {
		c.evict(item)
		return nil, false
	}
	c.order.MoveToFront(item)
	return entry.payload, true
}

func (c *sharedMapCache) put(key sharedMapCacheKey, payload compressedMapResponse, now time.Time) {
	if len(payload) == 0 || len(payload) > min(c.maxBytes, sharedMapCacheEntryBytes) || c.maxEntries <= 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if old := c.byKey[key]; old != nil {
		c.evict(old)
	}
	for c.order.Len() >= c.maxEntries || c.bytes+len(payload) > c.maxBytes {
		c.evict(c.order.Back())
	}
	entry := sharedMapCacheEntry{key, payload, now.Add(sharedMapCacheAge)}
	c.byKey[key] = c.order.PushFront(entry)
	c.bytes += len(payload)
}

func (c *sharedMapCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.byKey)
	c.order.Init()
	c.bytes = 0
}

func (s *service) sharedMapResult(ctx context.Context, key sharedMapCacheKey,
	build func() (compressedMapResponse, error)) (compressedMapResponse, error) {
	generation, ok := ctx.Value(communityGenerationKey{}).(uint64)
	if !ok || s.sharedMaps == nil {
		return build()
	}
	key.generation = generation
	if value, ok := s.sharedMaps.get(key, time.Now()); ok {
		return value, nil
	}
	value, err := build()
	if err != nil {
		return nil, err
	}
	// Use the same lock order as generation changes. A slow read must
	// never repopulate the cache with a snapshot invalidated during build.
	s.communityPublication.RLock()
	defer s.communityPublication.RUnlock()
	if generation == s.communityGeneration {
		s.sharedMaps.put(key, value, time.Now())
	}
	return value, nil
}

func (data compressedMapResponse) withKnown(query *mapTransportQuery) (compressedMapResponse, error) {
	if query == nil || len(query.known) == 0 {
		return data, nil
	}
	var response map[string]json.RawMessage
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, err
	}
	var tiles []mapTransportTile
	if err := json.Unmarshal(response["tiles"], &tiles); err != nil {
		return nil, err
	}
	changed := false
	for i := range tiles {
		id, err := parseCellID(tiles[i].ID)
		if err != nil {
			return nil, err
		}
		if query.known[id] == tiles[i].Key {
			tiles[i].Cells = nil
			changed = true
		}
	}
	if !changed {
		return data, nil
	}
	encoded, err := json.Marshal(tiles)
	if err != nil {
		return nil, err
	}
	response["tiles"] = encoded
	return json.Marshal(response)
}
