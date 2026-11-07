package federation

import (
	"encoding/json"
	"github.com/tauliang/cax/api"
	"strings"
	"testing"
	"time"
)

func TestGeneratedLifecycleEnumsAgreeWithStrictSchema(t *testing.T) {
	v, err := api.NewEventsValidator()
	if err != nil {
		t.Fatal(err)
	}
	good := LifecycleInvalidation{Id: strings.Repeat("a", 32), Version: N100, Issuer: "agency-a", Audience: Cax, ServiceId: "demo-a", Type: RequestChanged, OccurredAt: time.Now(), ExpiresAt: time.Now().Add(time.Minute), AggregateVersion: 1, SubscriptionHandle: strings.Repeat("h", 43), ConsentGeneration: 1}
	for _, kind := range []LifecycleInvalidationType{RequestChanged, GrantChanged, "login", ""} {
		event := good
		event.Type = kind
		raw, _ := json.Marshal(event)
		if (v.Check("LifecycleInvalidation", raw) == nil) != kind.Valid() {
			t.Fatal("generated event type and schema disagree")
		}
	}
	for _, aud := range []LifecycleInvalidationAudience{Cax, "agency-a"} {
		event := good
		event.Audience = aud
		raw, _ := json.Marshal(event)
		if (v.Check("LifecycleInvalidation", raw) == nil) != aud.Valid() {
			t.Fatal("generated audience and schema disagree")
		}
	}
	for _, version := range []LifecycleInvalidationVersion{N100, "2.0.0"} {
		event := good
		event.Version = version
		raw, _ := json.Marshal(event)
		if (v.Check("LifecycleInvalidation", raw) == nil) != version.Valid() {
			t.Fatal("generated version and schema disagree")
		}
	}
}
