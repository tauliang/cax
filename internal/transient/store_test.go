package transient

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPeekCannotKeepAnIdleSessionAlive(t *testing.T) {
	now := time.Now()
	s := New[string](Options{Idle: time.Minute, Lifetime: time.Hour, Now: func() time.Time { return now }})
	if err := s.Put("context", "verified"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(59 * time.Second)
	if value, ok := s.Peek("context"); !ok || value != "verified" {
		t.Fatal("live context unavailable")
	}
	now = now.Add(time.Second)
	if _, ok := s.Peek("context"); ok {
		t.Fatal("introspection extended idle lifetime")
	}
	if s.Len() != 0 {
		t.Fatal("expired value retained")
	}
	if _, ok := s.Peek("unknown"); ok {
		t.Fatal("missing value found")
	}
}
func TestClearInvalidatesAllExistingValues(t *testing.T) {
	s := New[string](Options{})
	_ = s.Put("a", "private")
	_ = s.Put("b", "private")
	s.Clear()
	if s.Len() != 0 {
		t.Fatal("reset retained contexts")
	}
	if _, ok := s.Get("a"); ok {
		t.Fatal("cleared context available")
	}
	if err := s.Put("new", "fresh"); err != nil {
		t.Fatal(err)
	}
}

func TestExpiryIdleAndAbsoluteDoNotExtendEachOther(t *testing.T) {
	now := time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)
	s := New[string](Options{Capacity: 2, Idle: 15 * time.Minute, Lifetime: 60 * time.Minute, Now: func() time.Time { return now }})
	if err := s.Put("a", "secret"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(14 * time.Minute)
	if v, ok := s.Get("a"); !ok || v != "secret" {
		t.Fatal("active session unavailable")
	}
	now = now.Add(15 * time.Minute)
	if _, ok := s.Get("a"); ok {
		t.Fatal("idle-expired entry returned")
	}
	if err := s.Put("a", "new"); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		now = now.Add(14 * time.Minute)
		if _, ok := s.Get("a"); !ok {
			t.Fatal("entry expired before absolute deadline")
		}
	}
	now = now.Add(4 * time.Minute)
	if _, ok := s.Get("a"); ok {
		t.Fatal("absolute expiry extended by activity")
	}
}

func TestBoundedCapacityEvictionAndSingleUse(t *testing.T) {
	now := time.Now()
	s := New[string](Options{Capacity: 1, Lifetime: time.Minute, Now: func() time.Time { return now }})
	if err := s.Put("a", "value"); err != nil {
		t.Fatal(err)
	}
	if err := s.Put("a", "replacement"); err != ErrExists {
		t.Fatalf("duplicate replaced entry: %v", err)
	}
	if err := s.Put("b", "value"); err != ErrFull {
		t.Fatalf("capacity ignored: %v", err)
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, ok := s.Take("a"); ok {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 {
		t.Fatalf("single-use entry consumed %d times", successes.Load())
	}
	if err := s.Put("b", "value"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if err := s.Put("c", "value"); err != nil {
		t.Fatalf("expired capacity not reclaimed: %v", err)
	}
	if s.Len() != 1 {
		t.Fatal("expired entries retained")
	}
	s.Delete("c")
	if s.Len() != 0 {
		t.Fatal("delete failed")
	}
}

func TestAtomicUpdateCannotReviveExpiredOrMissingState(t *testing.T) {
	now := time.Now()
	s := New[int](Options{Capacity: 1, Lifetime: time.Minute, Now: func() time.Time { return now }})
	if s.Update("missing", func(v int) int { return v + 1 }) {
		t.Fatal("missing state revived")
	}
	if err := s.Put("x", 0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() { defer wg.Done(); s.Update("x", func(v int) int { return v + 1 }) }()
	}
	wg.Wait()
	if v, ok := s.Get("x"); !ok || v != 30 {
		t.Fatalf("lost update: %d", v)
	}
	now = now.Add(time.Minute)
	if s.Update("x", func(v int) int { return v + 1 }) {
		t.Fatal("expired state revived")
	}
	if _, ok := s.Take("x"); ok {
		t.Fatal("expired entry consumed")
	}
	if err := s.Put("", 1); err == nil {
		t.Fatal("empty key accepted")
	}
}

func TestDeleteIfPreservesReplacementAndDeletesOnlyMatchingValue(t *testing.T) {
	s := New[string](Options{})
	if s.DeleteIf("absent", func(string) bool { t.Fatal("absent predicate called"); return true }) {
		t.Fatal("absent value deleted")
	}
	if err := s.Put("session", "replacement"); err != nil {
		t.Fatal(err)
	}
	if s.DeleteIf("session", func(value string) bool { return value == "old" }) {
		t.Fatal("old response deleted replacement")
	}
	if value, ok := s.Peek("session"); !ok || value != "replacement" {
		t.Fatal("replacement lost")
	}
	if !s.DeleteIf("session", func(value string) bool { return value == "replacement" }) {
		t.Fatal("matching context not deleted")
	}
	if _, ok := s.Peek("session"); ok {
		t.Fatal("deleted context survived")
	}
}

func TestPassiveMutationAtomicLifetimeAndNoIdleTouch(t *testing.T) {
	now := time.Now()
	s := New[int](Options{Capacity: 2, Idle: time.Minute, Lifetime: time.Hour, Now: func() time.Time { return now }})
	if err := s.Put("one", 1); err != nil {
		t.Fatal(err)
	}
	original := now
	now = now.Add(30 * time.Second)
	var wg sync.WaitGroup
	for range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.UpdateMatchingPassive(func(int) bool { return true }, func(v int, until time.Time) int {
				if !until.Equal(original.Add(time.Minute)) {
					t.Error("wrong passive validity")
				}
				return v + 1
			})
		}()
	}
	wg.Wait()
	if v, ok := s.Peek("one"); !ok || v != 31 {
		t.Fatal("lost atomic mutation", v)
	}
	now = original.Add(time.Minute)
	if s.UpdateMatchingPassive(func(int) bool { return true }, func(v int, _ time.Time) int { t.Error("expired callback"); return v }) {
		t.Fatal("passive mutation revived expiry")
	}
	if s.Len() != 0 {
		t.Fatal("expired record retained")
	}
}
