package web

import (
	"io"
	"net/http"
)

// Probes for Kubernetes and other monitors. They need no sign-in, so they say
// nothing beyond pass or fail; the reason for a failure goes to the log.

// livez reports that the process is responding. It leaves storage out on
// purpose: failing it gets Remy restarted, which would not mend a bad disk.
func livez(w http.ResponseWriter, _ *http.Request) {
	probe(w, http.StatusOK, "ok\n")
}

// healthz reports whether Remy can do its job, which takes a working data
// folder.
func (s *Server) healthz(w http.ResponseWriter, _ *http.Request) {
	if err := s.store.Check(); err != nil {
		if !s.sick.Swap(true) { // once, not at every probe
			s.log.Error("health check failing", "err", err)
		}
		probe(w, http.StatusServiceUnavailable, "unavailable\n")
		return
	}
	if s.sick.Swap(false) {
		s.log.Info("health check passing again")
	}
	probe(w, http.StatusOK, "ok\n")
}

func probe(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}
