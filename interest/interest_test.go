package interest_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/cybtachyon/sheidan/bus"
	"github.com/cybtachyon/sheidan/interest"
)

func testRegistry(t *testing.T) (*interest.Registry, *bus.NATSBus) {
	t.Helper()
	b, err := bus.NewMonolith(bus.Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("NewMonolith: %v", err)
	}
	r := interest.New(b)
	t.Cleanup(func() {
		_ = r.Close()
		_ = b.Close()
	})
	return r, b
}

func waitFor(t *testing.T, timeout time.Duration, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestSyncSubject(t *testing.T) {
	got, err := interest.SyncSubject("notes", "main")
	if err != nil || got != "pinia.sync.notes.main.>" {
		t.Fatalf("SyncSubject = %q, %v", got, err)
	}
	for _, tc := range [][2]string{{"", "main"}, {"notes", ""}, {"no.tes", "main"}, {"notes", "ma*in"}, {"notes", "main>"}} {
		if _, err := interest.SyncSubject(tc[0], tc[1]); err == nil {
			t.Errorf("SyncSubject(%q, %q) = nil error", tc[0], tc[1])
		}
	}
	plugin, scope, ok := interest.ParseSyncSubject("pinia.sync.notes.main.>")
	if !ok || plugin != "notes" || scope != "main" {
		t.Fatalf("ParseSyncSubject = %q, %q, %v", plugin, scope, ok)
	}
	for _, bad := range []string{"pinia.sync.notes.main", "pinia.sync.notes.>", "other.sync.notes.main.>", "pinia.sync.notes.main.extra.>", "pinia.sync.no.tes.main.>", ""} {
		if _, _, ok := interest.ParseSyncSubject(bad); ok {
			t.Errorf("ParseSyncSubject(%q) = ok, want false", bad)
		}
	}
}

func TestConcreteSubject(t *testing.T) {
	got, err := interest.ConcreteSubject("notes", "main", "urn:dc:iad1:notes:note-1")
	if err != nil || got != "pinia.sync.notes.main.urn:dc:iad1:notes:note-1" {
		t.Fatalf("ConcreteSubject = %q, %v", got, err)
	}
	if _, err := interest.ConcreteSubject("notes", "main", "a.b"); err == nil {
		t.Fatal("dotted key = nil error")
	}
	if _, err := interest.ConcreteSubject("notes", "main", ""); err == nil {
		t.Fatal("empty key = nil error")
	}
}

func TestSubscribeRegistersInterest(t *testing.T) {
	r, _ := testRegistry(t)
	if r.HasInterest("notes", "main") {
		t.Fatal("HasInterest before Subscribe = true")
	}
	sub, err := r.Subscribe("notes", "main", func(string, string, []byte) error { return nil })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	if !r.HasInterest("notes", "main") || r.Count("notes", "main") != 1 {
		t.Fatalf("HasInterest/Count after Subscribe = %v/%d", r.HasInterest("notes", "main"), r.Count("notes", "main"))
	}
	if keys := r.Interests(); len(keys) != 1 || keys[0] != (interest.Key{Plugin: "notes", Scope: "main"}) {
		t.Fatalf("Interests = %v", keys)
	}
	if err := sub.Unsubscribe(); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	if r.HasInterest("notes", "main") {
		t.Fatal("HasInterest after Unsubscribe = true")
	}
	// Idempotent second unsubscribe.
	if err := sub.Unsubscribe(); err != nil {
		t.Fatalf("second Unsubscribe: %v", err)
	}
}

func TestSubscribeValidation(t *testing.T) {
	r, _ := testRegistry(t)
	if _, err := r.Subscribe("notes", "main", nil); err == nil {
		t.Fatal("nil handler = nil error")
	}
	if _, err := r.Subscribe("no.tes", "main", func(string, string, []byte) error { return nil }); err == nil {
		t.Fatal("dotted plugin = nil error")
	}
}

func TestPublishFansOutToActiveInterests(t *testing.T) {
	r, _ := testRegistry(t)
	var mu sync.Mutex
	var gotA, gotB []string
	subA, err := r.Subscribe("notes", "main", func(subject string, _ string, payload []byte) error {
		mu.Lock()
		gotA = append(gotA, subject+"|"+string(payload))
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe A: %v", err)
	}
	defer func() { _ = subA.Unsubscribe() }()
	subB, err := r.Subscribe("notes", "main", func(subject string, _ string, payload []byte) error {
		mu.Lock()
		gotB = append(gotB, subject+"|"+string(payload))
		mu.Unlock()
		return nil
	})
	if err != nil {
		t.Fatalf("Subscribe B: %v", err)
	}
	defer func() { _ = subB.Unsubscribe() }()
	if r.Count("notes", "main") != 2 {
		t.Fatalf("Count = %d, want 2", r.Count("notes", "main"))
	}

	if err := r.Publish("notes", "main", "note-1", []byte(`{"title":"x"}`)); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	waitFor(t, 3*time.Second, "fan-out to both views", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(gotA) >= 1 && len(gotB) >= 1
	})
	mu.Lock()
	if gotA[0] != "pinia.sync.notes.main.note-1|"+`{"title":"x"}` || gotB[0] != gotA[0] {
		t.Fatalf("fan-out gotA=%v gotB=%v", gotA, gotB)
	}
	mu.Unlock()

	// Removing one view keeps the other receiving.
	_ = subA.Unsubscribe()
	if r.Count("notes", "main") != 1 {
		t.Fatalf("Count after one Unsubscribe = %d, want 1", r.Count("notes", "main"))
	}
	if err := r.Publish("notes", "main", "note-2", []byte("y")); err != nil {
		t.Fatalf("Publish after one Unsubscribe: %v", err)
	}
	waitFor(t, 3*time.Second, "remaining view receives", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(gotB) >= 2
	})
}

func TestPublishWithoutInterestIsDropped(t *testing.T) {
	r, b := testRegistry(t)
	// A raw bus subscriber proves the registry did not publish.
	raw := make(chan string, 4)
	sub, err := b.Subscribe("pinia.sync.notes.>", func(subject string, _ string, _ []byte) error {
		raw <- subject
		return nil
	})
	if err != nil {
		t.Fatalf("raw Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()

	// Nobody is interested: Publish is a no-op, not a bus message.
	if err := r.Publish("notes", "main", "note-1", []byte("dropped")); err != nil {
		t.Fatalf("Publish without interest: %v", err)
	}
	select {
	case got := <-raw:
		t.Fatalf("publish without interest reached bus as %q", got)
	case <-time.After(150 * time.Millisecond):
	}
	// Once interest exists, the same publish flows.
	interestSub, err := r.Subscribe("notes", "main", func(string, string, []byte) error { return nil })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = interestSub.Unsubscribe() }()
	if err := r.Publish("notes", "main", "note-1", []byte("live")); err != nil {
		t.Fatalf("Publish with interest: %v", err)
	}
	select {
	case got := <-raw:
		if got != "pinia.sync.notes.main.note-1" {
			t.Fatalf("raw received %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publish with interest did not reach bus")
	}
}

func TestPublishValidation(t *testing.T) {
	r, _ := testRegistry(t)
	if err := r.Publish("notes", "main", "a.b", nil); err == nil {
		t.Fatal("dotted key = nil error")
	}
}

func TestInterestScopesAreIndependent(t *testing.T) {
	r, _ := testRegistry(t)
	sub, err := r.Subscribe("notes", "detail", func(string, string, []byte) error { return nil })
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if r.HasInterest("notes", "main") {
		t.Fatal("detail interest leaked into main scope")
	}
	if err := r.Publish("notes", "main", "note-1", nil); err != nil {
		t.Fatalf("Publish main (no interest): %v", err)
	}
	if keys := r.Interests(); len(keys) != 1 || keys[0].Scope != "detail" {
		t.Fatalf("Interests = %v", keys)
	}
}

func TestHandlerErrorCounted(t *testing.T) {
	r, _ := testRegistry(t)
	sub, err := r.Subscribe("notes", "main", func(string, string, []byte) error {
		return errors.New("render failed")
	})
	if err != nil {
		t.Fatalf("Subscribe: %v", err)
	}
	defer func() { _ = sub.Unsubscribe() }()
	if err := r.Publish("notes", "main", "note-1", nil); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	waitFor(t, 3*time.Second, "delivery error count", func() bool { return r.DeliveryErrors() >= 1 })
}

func TestRegistryCloseIdempotent(t *testing.T) {
	r, _ := testRegistry(t)
	_, _ = r.Subscribe("notes", "main", func(string, string, []byte) error { return nil })
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if _, err := r.Subscribe("notes", "main", func(string, string, []byte) error { return nil }); err == nil {
		t.Fatal("Subscribe after Close = nil error")
	}
}
