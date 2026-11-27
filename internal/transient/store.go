// Package transient provides bounded process-local, expiry-aware state. Values
// containing maps, slices, or pointers must be immutable outside Update.
package transient

import (
	"errors"
	"sync"
	"time"
)

var ErrExists = errors.New("entry exists")
var ErrFull = errors.New("transient store full")

type Options struct {
	Capacity       int
	Idle, Lifetime time.Duration
	Now            func() time.Time
}
type entry[T any] struct {
	value            T
	created, touched time.Time
}
type Store[T any] struct {
	mu      sync.Mutex
	opts    Options
	entries map[string]entry[T]
}

func New[T any](o Options) *Store[T] {
	if o.Capacity <= 0 {
		o.Capacity = 10000
	}
	if o.Lifetime <= 0 {
		o.Lifetime = time.Hour
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Store[T]{opts: o, entries: make(map[string]entry[T])}
}
func (s *Store[T]) expired(e entry[T], now time.Time) bool {
	return !now.Before(e.created.Add(s.opts.Lifetime)) || (s.opts.Idle > 0 && !now.Before(e.touched.Add(s.opts.Idle)))
}
func (s *Store[T]) purge(now time.Time) {
	for k, e := range s.entries {
		if s.expired(e, now) {
			delete(s.entries, k)
		}
	}
}
func (s *Store[T]) Put(key string, v T) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	s.purge(now)
	if key == "" {
		return errors.New("empty transient key")
	}
	if _, ok := s.entries[key]; ok {
		return ErrExists
	}
	if len(s.entries) >= s.opts.Capacity {
		return ErrFull
	}
	s.entries[key] = entry[T]{v, now, now}
	return nil
}
func (s *Store[T]) Get(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero T
	e, ok := s.entries[key]
	now := s.opts.Now()
	if !ok || s.expired(e, now) {
		delete(s.entries, key)
		return zero, false
	}
	e.touched = now
	s.entries[key] = e
	return e.value, true
}

// Peek validates a value without recording user activity. Resource-server
// introspection must not keep the citizen's parent login alive indefinitely.
func (s *Store[T]) Peek(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero T
	e, ok := s.entries[key]
	if !ok || s.expired(e, s.opts.Now()) {
		delete(s.entries, key)
		return zero, false
	}
	return e.value, true
}
func (s *Store[T]) Take(key string) (T, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero T
	e, ok := s.entries[key]
	delete(s.entries, key)
	if !ok || s.expired(e, s.opts.Now()) {
		return zero, false
	}
	return e.value, true
}
func (s *Store[T]) Update(key string, f func(T) T) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	now := s.opts.Now()
	if !ok || s.expired(e, now) {
		delete(s.entries, key)
		return false
	}
	e.value = f(e.value)
	e.touched = now
	s.entries[key] = e
	return true
}

// UpdatePassive updates one live entry without recording user activity.
// The callback receives its existing idle/absolute validity bound.
func (s *Store[T]) UpdatePassive(key string, f func(T, time.Time) T) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	now := s.opts.Now()
	if !ok || s.expired(e, now) {
		delete(s.entries, key)
		return false
	}
	until := e.created.Add(s.opts.Lifetime)
	if s.opts.Idle > 0 && e.touched.Add(s.opts.Idle).Before(until) {
		until = e.touched.Add(s.opts.Idle)
	}
	e.value = f(e.value, until)
	s.entries[key] = e
	return true
}
func (s *Store[T]) Delete(key string) { s.mu.Lock(); defer s.mu.Unlock(); delete(s.entries, key) }
func (s *Store[T]) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.entries)
}
func (s *Store[T]) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.purge(s.opts.Now())
	return len(s.entries)
}

// DeleteIf retires a captured context atomically without deleting its replacement.
func (s *Store[T]) DeleteIf(key string, matches func(T) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.entries[key]
	if !ok || !matches(e.value) {
		return false
	}
	delete(s.entries, key)
	return true
}

// UpdateMatchingPassive atomically finds and updates the first matching live
// entry without recording user activity. The callback receives the existing
// store validity bound. Predicates/callbacks must not call this store or acquire
// locks held by other store callbacks. Scans are bounded by Options.Capacity.
func (s *Store[T]) UpdateMatchingPassive(matches func(T) bool, update func(T, time.Time) T) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.opts.Now()
	for key, e := range s.entries {
		if s.expired(e, now) {
			delete(s.entries, key)
			continue
		}
		if !matches(e.value) {
			continue
		}
		until := e.created.Add(s.opts.Lifetime)
		if s.opts.Idle > 0 && e.touched.Add(s.opts.Idle).Before(until) {
			until = e.touched.Add(s.opts.Idle)
		}
		e.value = update(e.value, until)
		s.entries[key] = e
		return true
	}
	return false
}
