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
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SENERGY-Platform/device-command/pkg/configuration"
)

var testCommandMessage = CommandMessage{
	FunctionId: "urn:infai:ses:controlling-function:on",
	DeviceId:   "lamp",
	ServiceId:  "setOn",
	Input:      map[string]interface{}{"on": true, "level": 5},
}

func newTestStore(t *testing.T) *MemoryIdempotencyStore {
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	return NewMemoryIdempotencyStore(ctx, time.Hour)
}

func TestMemoryIdempotencyStoreClaimsAnUnknownKey(t *testing.T) {
	store := newTestStore(t)
	claimed, _, err := store.Claim(context.Background(), "k", time.Minute)
	if err != nil || !claimed {
		t.Fatal(claimed, err)
	}
}

func TestMemoryIdempotencyStoreReturnsTheResultWithinTheWindow(t *testing.T) {
	store := newTestStore(t)
	store.Claim(context.Background(), "k", time.Minute)
	store.Complete(context.Background(), "k", BatchResultElement{StatusCode: 200, Message: "done"}, time.Minute)

	claimed, result, err := store.Claim(context.Background(), "k", time.Minute)
	if err != nil || claimed {
		t.Fatal(claimed, err)
	}
	if result.StatusCode != 200 || result.Message != "done" {
		t.Error(result)
	}
}

func TestMemoryIdempotencyStoreWaitsForTheRunningCommand(t *testing.T) {
	store := newTestStore(t)
	store.Claim(context.Background(), "k", time.Minute)

	type claimResult struct {
		claimed bool
		result  BatchResultElement
		err     error
	}
	waiting := make(chan claimResult, 1)
	go func() {
		claimed, result, err := store.Claim(context.Background(), "k", time.Minute)
		waiting <- claimResult{claimed, result, err}
	}()

	select {
	case r := <-waiting:
		t.Fatal("returned before the command completed", r)
	case <-time.After(50 * time.Millisecond):
	}

	store.Complete(context.Background(), "k", BatchResultElement{StatusCode: 200, Message: "done"}, time.Minute)
	select {
	case r := <-waiting:
		if r.err != nil || r.claimed || r.result.Message != "done" {
			t.Error(r)
		}
	case <-time.After(time.Second):
		t.Fatal("still waiting after the command completed")
	}
}

func TestMemoryIdempotencyStoreStopsWaitingWhenTheRequestEnds(t *testing.T) {
	store := newTestStore(t)
	store.Claim(context.Background(), "k", time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	claimed, _, err := store.Claim(ctx, "k", time.Minute)
	if claimed || !errors.Is(err, context.DeadlineExceeded) {
		t.Error(claimed, err)
	}
}

func TestMemoryIdempotencyStoreClaimsAgainAfterTheWindow(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	store.now = func() time.Time { return now }
	store.Claim(context.Background(), "k", time.Minute)
	store.Complete(context.Background(), "k", BatchResultElement{StatusCode: 200}, time.Minute)

	now = now.Add(time.Minute - time.Nanosecond)
	if claimed, _, _ := store.Claim(context.Background(), "k", time.Minute); claimed {
		t.Fatal("claimed within the window")
	}
	now = now.Add(time.Nanosecond)
	if claimed, _, _ := store.Claim(context.Background(), "k", time.Minute); !claimed {
		t.Fatal("not claimed after the window")
	}
}

func TestMemoryIdempotencyStoreKeepsNothingForAZeroWindow(t *testing.T) {
	store := newTestStore(t)
	store.Claim(context.Background(), "k", time.Minute)

	waiting := make(chan BatchResultElement, 1)
	go func() {
		_, result, _ := store.Claim(context.Background(), "k", time.Minute)
		waiting <- result
	}()
	time.Sleep(50 * time.Millisecond)
	store.Complete(context.Background(), "k", BatchResultElement{StatusCode: 500, Message: "failed"}, 0)

	if result := <-waiting; result.Message != "failed" {
		t.Error("waiting request did not get the result", result)
	}
	if claimed, _, _ := store.Claim(context.Background(), "k", time.Minute); !claimed {
		t.Error("result kept for a zero window")
	}
}

func TestMemoryIdempotencyStoreRemovesOnlyExpiredResults(t *testing.T) {
	store := newTestStore(t)
	now := time.Now()
	store.now = func() time.Time { return now }
	store.Claim(context.Background(), "expired", time.Minute)
	store.Complete(context.Background(), "expired", BatchResultElement{}, time.Second)
	store.Claim(context.Background(), "kept", time.Minute)
	store.Complete(context.Background(), "kept", BatchResultElement{}, time.Hour)
	store.Claim(context.Background(), "running", time.Minute)

	now = now.Add(time.Minute)
	store.removeExpired()

	if _, ok := store.entries["expired"]; ok {
		t.Error("expired result kept")
	}
	if _, ok := store.entries["kept"]; !ok {
		t.Error("result within its window removed")
	}
	if _, ok := store.entries["running"]; !ok {
		t.Error("running command removed")
	}
}

func TestIdempotencyKeyIsTheSameForBothSpellingsOfAnAspect(t *testing.T) {
	deprecated := testCommandMessage
	deprecated.AspectId = "urn:infai:ses:aspect:inside"
	list := testCommandMessage
	list.AspectIds = []string{"urn:infai:ses:aspect:inside"}
	deprecated.SetAspectIds()
	list.SetAspectIds()

	a, _ := idempotencyKey("user", "batch", deprecated)
	b, _ := idempotencyKey("user", "batch", list)
	if a != b {
		t.Error(a, b)
	}
}

func TestIdempotencyKeyDiffersByUserBatchKeyAndCommand(t *testing.T) {
	base, _ := idempotencyKey("user", "batch", testCommandMessage)
	otherInput := testCommandMessage
	otherInput.Input = map[string]interface{}{"on": true, "level": 6}

	otherUser, _ := idempotencyKey("other", "batch", testCommandMessage)
	otherBatch, _ := idempotencyKey("user", "other", testCommandMessage)
	otherCommand, _ := idempotencyKey("user", "batch", otherInput)
	//the separation of the fields must not let one move into the next
	shifted, _ := idempotencyKey("userb", "atch", testCommandMessage)

	for name, key := range map[string]string{"user": otherUser, "batch key": otherBatch, "command": otherCommand, "shifted": shifted} {
		if key == base {
			t.Error("same key for another", name)
		}
	}
}

type countingRun struct {
	// status is the status of the result, 200 if not set
	status int
	calls  atomic.Int32
	// release blocks the run until closed, if set
	release chan struct{}
	ctxErr  atomic.Value
}

func (this *countingRun) run(ctx context.Context) BatchResultElement {
	this.calls.Add(1)
	if this.release != nil {
		<-this.release
	}
	if ctx.Err() != nil {
		this.ctxErr.Store(ctx.Err())
	}
	status := this.status
	if status == 0 {
		status = http.StatusOK
	}
	return BatchResultElement{StatusCode: status, Message: "switched"}
}

func newIdempotentCommand(store IdempotencyStore) *Command {
	return &Command{config: configuration.Config{}, idempotency: store}
}

var testIdempotency = Idempotency{Key: "batch-1", Window: time.Hour}

func TestRunIdempotentRunsARepeatedCommandOnce(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{}

	first := cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)
	second := cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)

	if calls := run.calls.Load(); calls != 1 {
		t.Error("calls", calls)
	}
	if first.Message != "switched" || second.Message != "switched" {
		t.Error(first, second)
	}
}

func TestRunIdempotentLetsARepetitionWaitForTheRunningCommand(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{release: make(chan struct{})}

	wg := sync.WaitGroup{}
	results := make([]BatchResultElement, 2)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(run.release)
	wg.Wait()

	if calls := run.calls.Load(); calls != 1 {
		t.Error("calls", calls)
	}
	for _, result := range results {
		if result.Message != "switched" {
			t.Error(results)
		}
	}
}

func TestRunIdempotentRunsTheCommandOfAnotherUser(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{}

	cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)
	cmd.runIdempotent(context.Background(), "other", testIdempotency, testCommandMessage, time.Minute, run.run)

	if calls := run.calls.Load(); calls != 2 {
		t.Error("calls", calls)
	}
}

func TestRunIdempotentFinishesTheCommandAfterTheClientLeft(t *testing.T) {
	store := newTestStore(t)
	cmd := newIdempotentCommand(store)
	run := &countingRun{release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())

	done := make(chan struct{})
	go func() {
		defer close(done)
		cmd.runIdempotent(ctx, "user", testIdempotency, testCommandMessage, time.Minute, run.run)
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	close(run.release)
	<-done

	if err := run.ctxErr.Load(); err != nil {
		t.Error("command ran on the canceled request context:", err)
	}
	repeated := cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)
	if repeated.Message != "switched" || run.calls.Load() != 1 {
		t.Error(repeated, run.calls.Load())
	}
}

type failingStore struct{}

func (failingStore) Claim(context.Context, string, time.Duration) (bool, BatchResultElement, error) {
	return false, BatchResultElement{}, errors.New("store unavailable")
}

func (failingStore) Complete(context.Context, string, BatchResultElement, time.Duration) error {
	return nil
}

func TestRunIdempotentDoesNotRunTheCommandIfTheStoreFails(t *testing.T) {
	cmd := newIdempotentCommand(failingStore{})
	run := &countingRun{}

	result := cmd.runIdempotent(context.Background(), "user", testIdempotency, testCommandMessage, time.Minute, run.run)

	if run.calls.Load() != 0 {
		t.Error("command ran")
	}
	if result.StatusCode != http.StatusInternalServerError {
		t.Error(result)
	}
}

func TestRunIdempotentRunsAFailedCommandAgainWithoutStoreErrors(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{status: http.StatusInternalServerError}
	idempotency := Idempotency{Key: "batch-1", Window: time.Hour, StoreErrors: false}

	cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)
	cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)

	if calls := run.calls.Load(); calls != 2 {
		t.Error("calls", calls)
	}
}

func TestRunIdempotentKeepsASuccessWithoutStoreErrors(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{}
	idempotency := Idempotency{Key: "batch-1", Window: time.Hour, StoreErrors: false}

	cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)
	cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)

	if calls := run.calls.Load(); calls != 1 {
		t.Error("calls", calls)
	}
}

func TestRunIdempotentKeepsAFailureWithStoreErrors(t *testing.T) {
	cmd := newIdempotentCommand(newTestStore(t))
	run := &countingRun{status: http.StatusRequestTimeout}
	idempotency := Idempotency{Key: "batch-1", Window: time.Hour, StoreErrors: true}

	cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)
	repeated := cmd.runIdempotent(context.Background(), "user", idempotency, testCommandMessage, time.Minute, run.run)

	if calls := run.calls.Load(); calls != 1 {
		t.Error("calls", calls)
	}
	if repeated.StatusCode != http.StatusRequestTimeout {
		t.Error(repeated)
	}
}
