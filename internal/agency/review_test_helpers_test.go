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

func setGrantForTest(ctx context.Context, s *Store, operator, subject, state string) error {
	i, err := s.Inspect(ctx, subject)
	if err != nil {
		return err
	}
	p := ReviewerPrincipal{ID: operator, AgencyID: s.opts.AgencyID, Roles: []string{"reviewer"}}
	_, err = s.ReviewGrant(ctx, p, i.AccountID, i.Grant.Version, opaque("test_"), GrantDecision{Action: map[string]string{"active": "resume", "suspended": "suspend", "revoked": "revoke"}[state]})
	return err
}
