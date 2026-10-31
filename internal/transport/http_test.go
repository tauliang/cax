package transport

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStrictJSONBoundaryAndSafeErrors(t *testing.T) {
	for _, tt := range []struct {
		name, body, content string
		want                int
	}{
		{"valid", `{"value":"safe"}`, "application/json", 200},
		{"unknown", `{"value":"safe","sub":"private"}`, "application/json", 400},
		{"malformed", `{`, "application/json", 400},
		{"trailing", `{"value":"safe"} {}`, "application/json", 400},
		{"oversize", `{"value":"` + strings.Repeat("a", 65536) + `"}`, "application/json", 400},
		{"wrong media", `{"value":"safe"}`, "text/plain", 415},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "https://portal.test/api", strings.NewReader(tt.body))
			r.Header.Set("Content-Type", tt.content)
			w := httptest.NewRecorder()
			var input struct {
				Value string `json:"value"`
			}
			if Decode(w, r, &input) {
				JSON(w, 200, input)
			}
			if w.Code != tt.want {
				t.Fatalf("status=%d want %d", w.Code, tt.want)
			}
			if strings.Contains(w.Body.String(), "private") {
				t.Fatal("error echoed sensitive payload")
			}
		})
	}
}

func TestSecurityHeadersAndCallerRequirement(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "https://portal.test/", nil)
	Secure(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := Caller(r, "cax"); err == nil {
			t.Error("unauthenticated internal caller accepted")
		}
		Error(w, 403, "forbidden", "Not authorized.")
	})).ServeHTTP(w, r)
	for _, h := range []string{"Content-Security-Policy", "Referrer-Policy", "X-Content-Type-Options", "Cache-Control"} {
		if w.Header().Get(h) == "" {
			t.Fatalf("missing security header %s", h)
		}
	}
	if w.Code != 403 || strings.Contains(w.Body.String(), "sub") {
		t.Fatal("unsafe error response")
	}
}
