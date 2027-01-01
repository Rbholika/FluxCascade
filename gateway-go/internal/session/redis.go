// Package session is the gateway's Redis-backed working set (D22, D24): task
// tool sets now, refs and compiled snapshots in later steps. Redis holds only
// hot, TTL'd, key-addressed data; the transcript is never stored (the client
// already owns it, D24), so losing Redis loses at most a task's frozen tool set,
// which the next request rebuilds.
//
// go-redis v9 is the client (named in the STEP-09 prompt). API used here —
// NewClient(&Options{Addr}), Set(ctx,key,val,ttl), Get(ctx,key) with the
// redis.Nil sentinel for a miss, Ping(ctx) — per the docs:
// https://pkg.go.dev/github.com/redis/go-redis/v9
package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
)

// RedisStore implements the task tool-set store and the content-addressed ref
// store over Redis. Snapshots (the rest of the LLD §3.3 Store interface) arrive
// in STEP-13.
type RedisStore struct {
	rdb     *redis.Client
	taskTTL time.Duration
	refTTL  time.Duration
}

// NewRedisStore builds a store against addr (host:port). It does not dial until
// the first command (go-redis connects lazily); call Ping for a readiness probe.
func NewRedisStore(addr string, taskTTL, refTTL time.Duration) *RedisStore {
	return &RedisStore{
		rdb:     redis.NewClient(&redis.Options{Addr: addr}),
		taskTTL: taskTTL,
		refTTL:  refTTL,
	}
}

// Ping checks connectivity for /readyz.
func (s *RedisStore) Ping(ctx context.Context) error { return s.rdb.Ping(ctx).Err() }

// Close releases the connection pool.
func (s *RedisStore) Close() error { return s.rdb.Close() }

// taskKey matches docs/04 §4.5: flux:task:{session}:{task}.
func taskKey(sessionID, taskID string) string {
	return "flux:task:" + sessionID + ":" + taskID
}

// taskRecord is the stored value. We persist the FULL tool schemas, not just the
// names docs/04 §4.5 sketches: the whole point of per_task is that the frozen set
// resends byte-for-byte every turn (stable cache prefix, STEP-10), and storing
// the schemas avoids a catalog round-trip on every turn to rebuild them.
type taskRecord struct {
	Tools     []canonical.Tool `json:"tools"`
	CreatedAt time.Time        `json:"created_at"`
}

// GetTaskTools returns the frozen tool set for a task. ok is false on a miss
// (including when Redis has evicted the key under its LRU policy), so the caller
// re-selects. A connection error is returned as err (the caller degrades).
func (s *RedisStore) GetTaskTools(ctx context.Context, sessionID, taskID string) ([]canonical.Tool, bool, error) {
	b, err := s.rdb.Get(ctx, taskKey(sessionID, taskID)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var rec taskRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		// A corrupt value is treated as a miss, not a hard error: re-selecting
		// is always safe and cheap.
		return nil, false, nil
	}
	return rec.Tools, true, nil
}

// PutTaskTools freezes a task's tool set with the configured TTL.
func (s *RedisStore) PutTaskTools(ctx context.Context, sessionID, taskID string, tools []canonical.Tool) error {
	b, err := json.Marshal(taskRecord{Tools: tools, CreatedAt: time.Now().UTC()})
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, taskKey(sessionID, taskID), b, s.taskTTL).Err()
}

// serveKey tracks which provider most recently served a compiled prefix, for
// D28 cache-aware hedging. It is NOT session-scoped: a provider's prompt cache is
// keyed on the prefix bytes, so warmth carries across sessions that share a
// prefix. The TTL is the warm window (a stand-in for the provider's cache TTL),
// so an expired key reads as "cold" with no extra bookkeeping.
func serveKey(prefixHash string) string { return "flux:serve:" + prefixHash }

// RecordServe notes that provider served prefixHash, resetting the warm TTL.
func (s *RedisStore) RecordServe(ctx context.Context, prefixHash, provider string, ttl time.Duration) error {
	if prefixHash == "" || ttl <= 0 {
		return nil
	}
	return s.rdb.Set(ctx, serveKey(prefixHash), provider, ttl).Err()
}

// ServedBy returns the provider that last served prefixHash within the warm
// window, if any. A miss (or error) reads as cold (ok=false).
func (s *RedisStore) ServedBy(ctx context.Context, prefixHash string) (string, bool) {
	if prefixHash == "" {
		return "", false
	}
	v, err := s.rdb.Get(ctx, serveKey(prefixHash)).Result()
	if err != nil {
		return "", false // redis.Nil miss or connection error: treat as cold
	}
	return v, true
}

// refKey matches docs/04 §4.5: flux:ref:{session}:{hash16}. The id is the first
// 16 hex chars of the content's SHA-256 (set by the offloader), so it is
// content-addressed — the same bytes always map to the same key (idempotent
// across turns, keeping the prefix stable) and the id has no enumeration value
// (T2). The session is part of the key, so a ref from another session is simply
// absent (cross-session deref → not found, T2).
func refKey(sessionID, id string) string { return "flux:ref:" + sessionID + ":" + id }

type refRecord struct {
	Content string `json:"content"`
	CType   string `json:"ctype"`
}

// PutRef stores raw tool-output bytes under its content hash, namespaced by
// session, with the ref TTL. id is supplied by the offloader (which computes the
// hash while building the projection) so the stored key and the projection agree.
func (s *RedisStore) PutRef(ctx context.Context, sessionID, id string, content []byte, ctype string) error {
	b, err := json.Marshal(refRecord{Content: string(content), CType: ctype})
	if err != nil {
		return err
	}
	return s.rdb.Set(ctx, refKey(sessionID, id), b, s.refTTL).Err()
}

// GetRef resolves a ref within one session. found is false for a miss, including
// a ref created in a different session (its key names that other session), which
// is how cross-session deref is denied structurally (T2).
func (s *RedisStore) GetRef(ctx context.Context, sessionID, id string) (content []byte, ctype string, found bool, err error) {
	b, err := s.rdb.Get(ctx, refKey(sessionID, id)).Bytes()
	if errors.Is(err, redis.Nil) {
		return nil, "", false, nil
	}
	if err != nil {
		return nil, "", false, err
	}
	var rec refRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return nil, "", false, nil
	}
	return []byte(rec.Content), rec.CType, true, nil
}
