package gateway

import (
	"net/http"

	"github.com/tauliang/cax/internal/transport"
)

func validInstance(value string) bool {
	if len(value) < 32 || len(value) > 128 {
		return false
	}
	for _, ch := range value {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-' || ch == '_') {
			return false
		}
	}
	return true
}

// Exactly one CAX instance is supported. A new authenticated instance revokes
// all old ephemeral authentication state; retries of the current ID never
// clear roots, including after arbitrarily long delays or a lost response.
func (g *Gateway) resetContexts(w http.ResponseWriter, r *http.Request) {
	if _, ok := caxCaller(w, r); !ok {
		return
	}
	var input struct {
		InstanceID string `json:"instance_id"`
	}
	if !transport.Decode(w, r, &input) {
		return
	}
	if !validInstance(input.InstanceID) {
		invalidLogin(w)
		return
	}
	g.resetMu.Lock()
	if input.InstanceID != g.instanceID {
		if _, retired := g.retiredInstances[input.InstanceID]; retired {
			g.resetMu.Unlock()
			transport.Error(w, http.StatusConflict, "instance_retired", "This CAX instance has been replaced.")
			return
		}
		// Never evict old IDs: an arbitrarily delayed retry must not become a
		// fresh reset. A gateway restart clears roots and this bounded history.
		if len(g.retiredInstances) >= 10000 {
			g.resetMu.Unlock()
			unavailable(w)
			return
		}
		if g.instanceID != "" {
			g.retiredInstances[g.instanceID] = struct{}{}
		}
		g.epoch.Add(1)
		g.transactions.Clear()
		g.providerTransactions.Clear()
		g.completions.Clear()
		g.verifications.Clear()
		g.contexts.Clear()
		g.agencySessions.Clear()
		g.instanceID = input.InstanceID
	}
	g.resetMu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
