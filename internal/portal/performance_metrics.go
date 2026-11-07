package portal

import (
	"net/http"
	"sync/atomic"

	"github.com/tauliang/cax/internal/transport"
)

// Counters are process-local and indexed only by the signed public service catalog.
type performanceCounters struct{ cacheHits, cacheMisses, fetchExecutions, agencyHTTPAttempts atomic.Uint64 }
type performanceValues struct {
	CacheHits          uint64 `json:"cache_hits"`
	CacheMisses        uint64 `json:"cache_misses"`
	FetchExecutions    uint64 `json:"fetch_executions"`
	AgencyHTTPAttempts uint64 `json:"agency_http_attempts"`
}

func (s *Server) performanceSnapshot() map[string]performanceValues {
	result := make(map[string]performanceValues, len(s.agencies))
	for id, route := range s.agencies {
		c := &route.performance
		result[id] = performanceValues{c.cacheHits.Load(), c.cacheMisses.Load(), c.fetchExecutions.Load(), c.agencyHTTPAttempts.Load()}
	}
	return result
}
func (s *Server) performanceMetrics(w http.ResponseWriter, r *http.Request) {
	if _, err := transport.Caller(r, "operator"); err != nil {
		transport.Error(w, http.StatusForbidden, "forbidden", "Operator authentication required.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	transport.JSON(w, http.StatusOK, struct {
		Services map[string]performanceValues `json:"services"`
	}{s.performanceSnapshot()})
}
