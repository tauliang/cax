package portal

import (
	"net/http"
	"strconv"
)

// One attempt per configured service/action survives either response boundary.
// Resolved metadata is retained until consent/session retirement or an explicit
// generation-checked new confirmation. There is no alias/history graph.
type pendingAttempt struct {
	Binding      ConsentBinding
	Key, Request string
	Version      int64
	Generation   uint64
	Resolved     bool
	Rejected     bool
}

func attemptKey(service, action string) string { return service + "/" + action }
func operationProtocol(r *http.Request) (string, uint64, bool) {
	intent, value := r.Header.Get("X-CAX-Operation-Intent"), r.Header.Get("X-CAX-Operation-Generation")
	if intent == "" && value == "" {
		return "", 0, true
	}
	if intent != "new" && intent != "retry" {
		return "", 0, false
	}
	generation, err := strconv.ParseUint(value, 10, 64)
	return intent, generation, err == nil && value == strconv.FormatUint(generation, 10)
}
func (s *Server) reserveAttempt(id string, captured session, service string, op operation) (operation, bool) {
	if op.action != "request_access" && op.action != "cancel_request" {
		return op, true
	}
	key := attemptKey(service, op.action)
	valid := false
	s.sessions.Update(id, func(current session) session {
		if current.Closing || current.Generation != captured.Generation || current.Bindings[service] != captured.Bindings[service] {
			return current
		}
		if _, ok := current.Consents[service]; !ok {
			return current
		}
		prior := current.OperationGenerations[key]
		if prior == ^uint64(0) {
			return current
		}
		generation := prior + 1
		if previous, ok := current.Attempts[key]; ok {
			if previous.Binding != captured.Bindings[service] {
				return current
			}
			replay := previous.Request == op.requestID && ((op.intent == "" && previous.Key == op.idempotencyKey) || (op.intent == "retry" && op.generation == previous.Generation) || (op.intent == "new" && previous.Key == op.idempotencyKey && previous.Generation > 0 && op.generation == previous.Generation-1))
			if replay {
				op.idempotencyKey = previous.Key
				op.expectedVersion = previous.Version
				valid = true
				return current
			}
			if op.intent != "new" || op.generation != previous.Generation || !previous.Resolved || op.idempotencyKey == previous.Key || (op.action == "cancel_request" && previous.Request == op.requestID && !previous.Rejected) || previous.Generation == ^uint64(0) {
				return current
			}
			generation = previous.Generation + 1
		} else if op.intent == "retry" || op.generation != prior || (op.intent == "" && prior != 0) {
			return current
		}
		if op.idempotencyKey == "" {
			op.idempotencyKey = random()
		}
		current = clone(current)
		current.OperationGenerations[key] = generation
		current.SelectionRevision++
		current.Attempts[key] = pendingAttempt{Binding: captured.Bindings[service], Key: op.idempotencyKey, Request: op.requestID, Version: op.expectedVersion, Generation: generation}
		valid = true
		return current
	})
	return op, valid
}
func (s *Server) finishAttempt(id string, captured session, service string, op operation, err error) {
	if err != nil && errorStatus(err) == http.StatusServiceUnavailable {
		return
	}
	key := attemptKey(service, op.action)
	s.sessions.Update(id, func(current session) session {
		if current.Generation == captured.Generation && current.Bindings[service] == captured.Bindings[service] {
			if previous, ok := current.Attempts[key]; ok && previous.Key == op.idempotencyKey {
				current = clone(current)
				previous.Resolved = true
				previous.Rejected = err != nil
				current.Attempts[key] = previous
			}
		}
		return current
	})
}
