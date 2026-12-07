/*
 * Copyright 2026 InfAI (CC SES)
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *    http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package command

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sync"
	"time"
)

// Idempotency is the idempotency key of a batch and how long the results of its commands are
// kept. An empty Key runs every command, as without the feature.
type Idempotency struct {
	Key    string
	Window time.Duration
	// StoreErrors keeps a result with a status other than 200 like any other. Without it, such a
	// result reaches only the requests that wait for it, and a later repetition runs the command
	// again. That includes 408, after which the command may have reached the device.
	StoreErrors bool
}

// IdempotencyStore keeps the result of a command of a batch under a key derived from the user,
// the idempotency key of the batch and the command (see idempotencyKey). It decides which request
// runs a command and lets every other request with the same key wait for that result.
//
// The memory store serves a single instance. A store shared by several instances has to make
// Claim atomic across them and has to let a claim lapse after lease, so that the commands of an
// instance that died while running them are not blocked forever.
type IdempotencyStore interface {
	// Claim reports claimed == true if the key is neither running nor has a result within its
	// window; the caller then runs the command and has to call Complete. Otherwise Claim waits
	// until the running command completes or ctx ends, and returns its result.
	Claim(ctx context.Context, key string, lease time.Duration) (claimed bool, result BatchResultElement, err error)
	// Complete stores the result of a claimed key, hands it to the waiting requests and keeps
	// it for window. A window of zero keeps nothing: the next Claim of the key succeeds.
	Complete(ctx context.Context, key string, result BatchResultElement, window time.Duration) error
}

// idempotencyKey derives the key of one command. The command is expected with its aspects
// folded (SetAspectIds), so that both spellings of an aspect get the same key. The timeout and
// prefer_event_value are left out on purpose: a repeated control has to find its result even if
// the client changed them.
func idempotencyKey(userId string, batchKey string, cmd CommandMessage) (string, error) {
	encoded, err := json.Marshal([]interface{}{userId, batchKey, cmd})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// runIdempotent runs the command only if no other request with the same key did or does. The
// command runs without the cancellation of ctx: a client that drops its connection is the reason
// for the key, and its repetition has to find the complete result, not one cut short.
func (this *Command) runIdempotent(ctx context.Context, userId string, idempotency Idempotency, cmd CommandMessage, lease time.Duration, run func(ctx context.Context) BatchResultElement) BatchResultElement {
	key, err := idempotencyKey(userId, idempotency.Key, cmd)
	if err != nil {
		return BatchResultElement{StatusCode: http.StatusInternalServerError, Message: "unable to derive idempotency key: " + err.Error()}
	}
	claimed, result, err := this.idempotency.Claim(ctx, key, lease)
	if err != nil {
		//not running the command is safe; running it could repeat it
		return BatchResultElement{StatusCode: http.StatusInternalServerError, Message: "unable to claim idempotency key: " + err.Error()}
	}
	if !claimed {
		this.config.GetLogger().Debug("answer batch element from idempotency store", "user", userId)
		return result
	}
	ctx = context.WithoutCancel(ctx)
	result = run(ctx)
	window := idempotency.Window
	if !idempotency.StoreErrors && result.StatusCode != http.StatusOK {
		window = 0
	}
	err = this.idempotency.Complete(ctx, key, result, window)
	if err != nil {
		this.config.GetLogger().Warn("unable to store result for idempotency key, a repetition runs the command again", "user", userId, "error", err)
	}
	return result
}

// MemoryIdempotencyStore keeps the results in the process. They are lost on restart, and every
// instance has its own.
type MemoryIdempotencyStore struct {
	mux     sync.Mutex
	entries map[string]*memoryIdempotencyEntry
	now     func() time.Time
}

type memoryIdempotencyEntry struct {
	done    chan struct{} //closed by Complete
	result  BatchResultElement
	expires time.Time //set by Complete
}

func (this *memoryIdempotencyEntry) completed() bool {
	select {
	case <-this.done:
		return true
	default:
		return false
	}
}

// NewMemoryIdempotencyStore returns a store that removes expired results every cleanupInterval
// until ctx is done.
func NewMemoryIdempotencyStore(ctx context.Context, cleanupInterval time.Duration) *MemoryIdempotencyStore {
	result := &MemoryIdempotencyStore{entries: map[string]*memoryIdempotencyEntry{}, now: time.Now}
	go func() {
		ticker := time.NewTicker(cleanupInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				result.removeExpired()
			}
		}
	}()
	return result
}

// Claim ignores lease: a claim of this store ends with the process that runs the command.
func (this *MemoryIdempotencyStore) Claim(ctx context.Context, key string, lease time.Duration) (claimed bool, result BatchResultElement, err error) {
	this.mux.Lock()
	entry, ok := this.entries[key]
	if ok && entry.completed() && !this.now().Before(entry.expires) {
		ok = false
	}
	if !ok {
		this.entries[key] = &memoryIdempotencyEntry{done: make(chan struct{})}
		this.mux.Unlock()
		return true, result, nil
	}
	this.mux.Unlock()
	select {
	case <-entry.done:
		return false, entry.result, nil
	case <-ctx.Done():
		return false, result, ctx.Err()
	}
}

func (this *MemoryIdempotencyStore) Complete(_ context.Context, key string, result BatchResultElement, window time.Duration) error {
	this.mux.Lock()
	defer this.mux.Unlock()
	entry, ok := this.entries[key]
	if !ok || entry.completed() {
		//not claimed; keep the result anyway, a repetition should find it
		entry = &memoryIdempotencyEntry{done: make(chan struct{})}
		this.entries[key] = entry
	}
	entry.result = result
	entry.expires = this.now().Add(window)
	close(entry.done)
	return nil
}

func (this *MemoryIdempotencyStore) removeExpired() {
	this.mux.Lock()
	defer this.mux.Unlock()
	now := this.now()
	for key, entry := range this.entries {
		if entry.completed() && !now.Before(entry.expires) {
			delete(this.entries, key)
		}
	}
}
