package agency

import "time"

// BusinessNow is a local synthetic dependency only. Runtime wiring supplies no
// override; real-provider schedules always use wall time. SecurityNow is kept
// separate so advancing business time cannot freshen authentication evidence.
func (s *Store) securityNow() time.Time {
	if s.opts.SecurityNow != nil {
		return s.opts.SecurityNow().UTC()
	}
	return time.Now().UTC()
}
func (s *Store) businessNow(security time.Time) time.Time {
	if s.opts.AllowSyntheticBusinessClock && s.opts.BusinessNow != nil {
		return s.opts.BusinessNow().UTC()
	}
	return security
}
func (s *Store) defaultSchedule() GrantSchedule {
	now := s.businessNow(s.securityNow()).Truncate(time.Microsecond)
	return GrantSchedule{StartsAt: now, ExpiresAt: now.Add(24 * time.Hour), ReviewDueAt: now.Add(12 * time.Hour)}
}
