package portal

import (
	"context"
	"errors"
	"time"
)

// Bootstrap revokes the previous singleton CAX process's gateway contexts before
// this process can start a new login. Retries always send the same instance ID;
// the gateway treats repeats of its current ID as a no-op without TTL eviction.
// Public catalog and health handlers remain available while this is pending.
func (s *Server) Bootstrap(ctx context.Context) error {
	s.bootstrapMu.Lock()
	defer s.bootstrapMu.Unlock()
	if s.ready.Load() {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) {
		return errors.New("portal: configuration expired")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	input := struct {
		InstanceID string `json:"instance_id"`
	}{InstanceID: s.instanceID}
	if err := post(ctx, s.gateway, s.opts.GatewayURL+"/internal/v1/reset-contexts", input, nil); err != nil {
		return errors.New("portal: gateway reset unavailable")
	}
	if !s.opts.Now().Before(s.opts.ValidUntil) {
		return errors.New("portal: configuration expired")
	}
	s.ready.Store(true)
	return nil
}
