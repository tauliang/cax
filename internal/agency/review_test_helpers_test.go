package agency

import "context"

func reviewForTest(ctx context.Context, s *Store, operator, id, decision string) error {
	p := ReviewerPrincipal{ID: operator, AgencyID: s.opts.AgencyID, Roles: []string{"reviewer"}}
	_, err := s.TransitionRequest(ctx, p, id, 1, "test-"+id+"-"+decision, ReviewDecision{Action: decision})
	return err
}
func reviewPrincipalForTest(ctx context.Context, s *Store, p ReviewerPrincipal, id, decision string) error {
	_, err := s.TransitionRequest(ctx, p, id, 1, "test-"+id+"-"+decision, ReviewDecision{Action: decision})
	return err
}
