package service

import (
	"context"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fqix/lima-desktop/internal/lima"
	"github.com/fqix/lima-desktop/internal/lima/limatest"
)

const (
	listRunning = `{"name":"mgmt","status":"Running","vmType":"vz","arch":"aarch64","cpus":4,"memory":4294967296,"disk":42949672960,"sshLocalPort":63119}` + "\n"
	listStopped = `{"name":"mgmt","status":"Stopped","vmType":"vz","arch":"aarch64","cpus":4,"memory":4294967296,"disk":42949672960,"sshLocalPort":0}` + "\n"
	progressEvt = `{"instance":"mgmt","event":{"time":"2026-12-04T16:35:30.677009+08:00","status":{"requirementProgress":{"step":3,"total":11,"description":"Systemd to be available","done":true}}}}` + "\n"
)

type emitted struct {
	name string
	data any
}

// recorder collects the events the service emits, in place of the real Wails event bus.
type recorder struct {
	mu     sync.Mutex
	events []emitted
	notify chan struct{}
}

func newRecorder() *recorder { return &recorder{notify: make(chan struct{}, 64)} }

func (r *recorder) emit(name string, data any) {
	r.mu.Lock()
	r.events = append(r.events, emitted{name, data})
	r.mu.Unlock()
	select {
	case r.notify <- struct{}{}:
	default:
	}
}

func (r *recorder) named(name string) []emitted {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []emitted
	for _, e := range r.events {
		if e.name == name {
			out = append(out, e)
		}
	}
	return out
}

// waitFor waits until cond holds, and fails the test on timeout.
func (r *recorder) waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for !cond() {
		select {
		case <-r.notify:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// newTestService returns a service connected to the fake limactl, with the background loops
// not started.
func newTestService(t *testing.T) (*InstanceService, *limatest.Fake, *recorder) {
	t.Helper()
	fake := limatest.New(t)
	rec := newRecorder()
	s := NewInstanceService()
	s.emit = rec.emit
	s.client = lima.NewClientWithBinary(fake.Binary())
	return s, fake, rec
}

func TestRefreshEmitsOnlyWhenSnapshotChanges(t *testing.T) {
	s, fake, rec := newTestService(t)
	ctx := context.Background()

	fake.SetList(listRunning)
	s.refresh(ctx)
	s.refresh(ctx)
	if got := len(rec.named(eventInstancesChanged)); got != 1 {
		t.Fatalf("after two identical refreshes: %d events, want 1", got)
	}

	fake.SetList(listStopped)
	s.refresh(ctx)
	events := rec.named(eventInstancesChanged)
	if len(events) != 2 {
		t.Fatalf("after status change: %d events, want 2", len(events))
	}
	snap, ok := events[1].data.(Snapshot)
	if !ok || len(snap.Instances) != 1 || snap.Instances[0].Status != lima.StatusStopped {
		t.Errorf("unexpected snapshot: %#v", events[1].data)
	}
}

// When an operation begins or ends the instance list itself may be unchanged, but operations
// has changed and has to be pushed all the same.
func TestRefreshEmitsWhenOperationChanges(t *testing.T) {
	s, fake, rec := newTestService(t)
	ctx := context.Background()
	fake.SetList(listRunning)

	s.refresh(ctx)
	if err := s.beginOperation("mgmt", opStopping); err != nil {
		t.Fatal(err)
	}
	s.refresh(ctx)
	s.endOperation("mgmt")
	s.refresh(ctx)

	events := rec.named(eventInstancesChanged)
	if len(events) != 3 {
		t.Fatalf("%d events, want 3", len(events))
	}
	if op := events[1].data.(Snapshot).Operations["mgmt"]; op != opStopping {
		t.Errorf("operation during stop = %q, want %q", op, opStopping)
	}
	if ops := events[2].data.(Snapshot).Operations; len(ops) != 0 {
		t.Errorf("operations after stop = %v, want empty", ops)
	}
}

func TestSnapshotOperationsIsNeverNil(t *testing.T) {
	s, fake, _ := newTestService(t)
	fake.SetList(listRunning)
	snap, err := s.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	// A nil map serialises to null, and the frontend would fail reading it as an object.
	if snap.Operations == nil || snap.Instances == nil {
		t.Errorf("snapshot has nil fields: %#v", snap)
	}
}

func TestHandleEventEmitsProgressAndRequestsRefresh(t *testing.T) {
	s, _, rec := newTestService(t)

	s.handleEvent(lima.Event{
		Instance: "mgmt",
		Event: lima.EventPayload{Status: lima.EventStatus{
			RequirementProgress: &lima.RequirementProgress{Step: 3, Total: 11, Description: "Systemd to be available", Done: true},
		}},
	})

	events := rec.named(eventInstanceProgress)
	if len(events) != 1 {
		t.Fatalf("%d progress events, want 1", len(events))
	}
	want := Progress{Instance: "mgmt", Step: 3, Total: 11, Description: "Systemd to be available", Done: true}
	if got := events[0].data; got != want {
		t.Errorf("progress = %#v, want %#v", got, want)
	}
	select {
	case <-s.refreshCh:
	default:
		t.Error("event did not request a refresh")
	}

	// An event without progress only triggers a refresh; no progress event is sent.
	s.handleEvent(lima.Event{Instance: "mgmt", Event: lima.EventPayload{Status: lima.EventStatus{Running: true}}})
	if got := len(rec.named(eventInstanceProgress)); got != 1 {
		t.Errorf("%d progress events after a non-progress event, want 1", got)
	}
}

func TestOperationsAreExclusivePerInstance(t *testing.T) {
	s, _, _ := newTestService(t)

	if err := s.beginOperation("mgmt", opStarting); err != nil {
		t.Fatal(err)
	}
	err := s.Stop(context.Background(), "mgmt", false)
	if err == nil || !strings.Contains(err.Error(), "busy") {
		t.Errorf("Stop while starting = %v, want busy error", err)
	}
	// Other instances are not affected.
	if err := s.beginOperation("worker", opStopping); err != nil {
		t.Errorf("operation on another instance was blocked: %v", err)
	}

	s.endOperation("mgmt")
	if err := s.Stop(context.Background(), "mgmt", false); err != nil {
		t.Errorf("Stop after the first operation finished: %v", err)
	}
}

func TestOperationClearsBusyStateOnSuccessAndFailure(t *testing.T) {
	s, fake, _ := newTestService(t)
	ctx := context.Background()

	if err := s.Stop(ctx, "mgmt", true); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if calls := fake.Calls(); len(calls) != 1 || calls[0] != "--tty=false stop --force mgmt" {
		t.Errorf("calls = %q", calls)
	}

	fake.Fail("FATA[0000] instance is protected\n")
	err := s.Delete(ctx, "mgmt", false)
	if err == nil || !strings.Contains(err.Error(), "instance is protected") {
		t.Errorf("Delete = %v, want error carrying stderr", err)
	}

	s.mu.Lock()
	remaining := len(s.operations)
	s.mu.Unlock()
	if remaining != 0 {
		t.Errorf("%d operations left after completion, want 0", remaining)
	}
}

func TestOperationRejectsInvalidName(t *testing.T) {
	s, fake, _ := newTestService(t)
	if err := s.Delete(context.Background(), "--force", true); err == nil {
		t.Error("Delete accepted an invalid name")
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("limactl was invoked: %q", calls)
	}
}

func TestServiceWithoutLimactl(t *testing.T) {
	s := NewInstanceService()
	s.initErr = lima.ErrNotFound
	ctx := context.Background()

	info := s.Info(ctx)
	if info.Available || info.Error == "" {
		t.Errorf("Info = %+v, want unavailable with an error", info)
	}
	if _, err := s.List(ctx); err == nil {
		t.Error("List succeeded without limactl")
	}
	if err := s.Start(ctx, "mgmt"); err == nil {
		t.Error("Start succeeded without limactl")
	}
	if err := s.ServiceShutdown(); err != nil {
		t.Errorf("ServiceShutdown = %v", err)
	}
}

func TestInfo(t *testing.T) {
	s, fake, _ := newTestService(t)
	info := s.Info(context.Background())
	want := Info{Available: true, Binary: fake.Binary(), Version: "9.9.9", Platform: runtime.GOOS + "/" + runtime.GOARCH}
	if info != want {
		t.Errorf("Info = %+v, want %+v", info, want)
	}
}

// Runs the background loops end to end: progress from the event stream is forwarded, the list
// is pushed, and on shutdown the child process and the goroutines all exit.
func TestBackgroundLoopsPushUpdatesAndShutDown(t *testing.T) {
	fake := limatest.New(t)
	fake.SetList(listRunning)
	fake.SetEvents(progressEvt)
	fake.BlockWatch()

	rec := newRecorder()
	s := NewInstanceService()
	s.emit = rec.emit
	s.startLoops(context.Background(), lima.NewClientWithBinary(fake.Binary()))

	rec.waitFor(t, "initial snapshot and progress", func() bool {
		return len(rec.named(eventInstancesChanged)) >= 1 && len(rec.named(eventInstanceProgress)) >= 1
	})

	fake.SetList(listStopped)
	s.requestRefresh()
	rec.waitFor(t, "snapshot after change", func() bool {
		events := rec.named(eventInstancesChanged)
		last := events[len(events)-1].data.(Snapshot)
		return len(last.Instances) == 1 && last.Instances[0].Status == lima.StatusStopped
	})

	done := make(chan error, 1)
	go func() { done <- s.ServiceShutdown() }()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("ServiceShutdown = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("ServiceShutdown did not return")
	}
}
