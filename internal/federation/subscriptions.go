package federation

// SubscribeRequest contains no subject selector. The agency derives ownership
// exclusively from the opaque encrypted assertion.
type SubscribeRequest struct {
	AgencyRequest
	Subscription Subscription `json:"subscription"`
}
