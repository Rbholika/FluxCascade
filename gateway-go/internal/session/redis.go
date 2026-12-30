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

// RedisStore implements the task tool-set store over Redis. Refs/snapshots
// (the rest of the LLD §3.3 Store interface) arrive in STEP-11/STEP-13.
type RedisStore struct {
	rdb     *redis.Client
	taskTTL time.Duration
}

// NewRedisStore builds a store against addr (host:port). It does not dial until
// the first command (go-redis connects lazily); call Ping for a readiness probe.
func NewRedisStore(addr string, taskTTL time.Duration) *RedisStore {
	return &RedisStore{
		rdb:     redis.NewClient(&redis.Options{Addr: addr}),
		taskTTL: taskTTL,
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
