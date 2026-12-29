package web

import (
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"remy/internal/store"
)

// recorder notes what a handler did, for the access log.
type recorder struct {
	http.ResponseWriter
	status int
	bytes  int64
	user   string // email, once signed in
	reason string // why the request was refused or failed
}

func (w *recorder) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *recorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// quiet lists requests that would bury the rest: probes come every few seconds,
// and one page of recipes asks for hundreds of photos.
var quiet = map[string]bool{
	"GET /livez":              true,
	"GET /healthz":            true,
	"GET /static/":            true,
	"GET /recipes/{id}/photo": true,
}

// logRequests writes one line per request. It leaves out the query string,
// which can hold what someone searched for.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &recorder{ResponseWriter: w}
		finished := false
		defer func() {
			args := []any{"method", r.Method, "path", logPath(r), "status", rec.status, "bytes", rec.bytes,
				"ms", time.Since(start).Milliseconds(), "ip", clientIP(r)}
			if f := r.Header.Get("X-Forwarded-For"); f != "" { // set by a proxy, or made up by the client
				args = append(args, "forwarded_for", f[:min(len(f), 200)])
			}
			if rec.user != "" {
				args = append(args, "user", rec.user)
			}
			if rec.reason != "" {
				args = append(args, "reason", rec.reason)
			}
			switch {
			case !finished:
				s.log.Error("request aborted", args...)
			case quiet[r.Pattern]: // failing probes are logged by healthz
				s.log.Debug("request", args...)
			case rec.status >= 500:
				s.log.Error("request", args...)
			default:
				s.log.Info("request", args...)
			}
		}()
		next.ServeHTTP(rec, r)
		finished = true
	})
}

// logPath is the path of a request without the secret of a public or print link.
func logPath(r *http.Request) string { return hideLink(r.URL.Path) }

func hideLink(path string) string {
	for _, kind := range []string{"/p/", "/print/"} {
		if rest, ok := strings.CutPrefix(path, kind); ok {
			_, after, _ := strings.Cut(rest, "/")
			return strings.TrimSuffix(kind+"(link)/"+after, "/")
		}
	}
	return path
}

// logURL is a web address without the secret of a public link on another Remy.
func logURL(addr string) string {
	u, err := url.Parse(addr)
	if err != nil {
		return "(not a web address)"
	}
	if hidden := hideLink(u.Path); hidden != u.Path {
		return u.Scheme + "://" + u.Host + hidden
	}
	return addr
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// note adds details to the request's line in the access log.
func note(w http.ResponseWriter, u *store.User, reason string) {
	if rec, ok := w.(*recorder); ok {
		if u != nil {
			rec.user = u.Email
		}
		if reason != "" {
			rec.reason = reason
		}
	}
}

// event logs something a user did that others may want to trace.
func (s *Server) event(u *store.User, msg string, args ...any) {
	s.log.Info(msg, append([]any{"user", u.Email}, args...)...)
}

// typedEmail is what someone entered as their email, unless it may be a
// password typed into the wrong field.
func typedEmail(s string) string {
	if !strings.Contains(s, "@") {
		return "(not an email address)"
	}
	return s[:min(len(s), 254)]
}
