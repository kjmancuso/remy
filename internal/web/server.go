// Package web serves Remy's pages.
package web

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"remy/internal/backup"
	"remy/internal/importer"
	"remy/internal/ingredient"
	"remy/internal/store"
)

//go:embed templates static
var files embed.FS

const (
	sessionCookie = "remy_session"
	flashCookie   = "remy_flash"
	viewCookie    = "remy_view"  // "list", or absent for cards
	themeCookie   = "remy_theme" // "light" or "dark", or absent to follow the device
	maxForm       = 32 << 20
	maxImport     = 2 << 30
)

type Server struct {
	store    *store.Store
	fetch    *importer.Fetcher
	pages    map[string]*template.Template
	assets   string // version of the static files
	attempts limiter
	prints   printLinks
	mux      http.Handler
	log      *slog.Logger
	sick     atomic.Bool // the last health check failed

	backups   *backup.Client
	backingUp sync.Mutex // held during a backup

	// setupCode must be entered to create the first account. It is only ever
	// written to the log, so that a stranger can't claim a new server first.
	setupCode string
	announce  sync.Once
}

type handler func(http.ResponseWriter, *http.Request, *store.User) error

func New(st *store.Store) *Server {
	s := newServer(st)
	s.mux = s.handler()
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func newServer(st *store.Store) *Server {
	s := &Server{store: st, log: slog.Default(), backups: backup.NewClient(), fetch: importer.NewFetcher(), pages: map[string]*template.Template{}, attempts: limiter{seen: map[string][]time.Time{}}, setupCode: rand.Text()[:12]}

	sum := sha256.New()
	names, _ := fs.Glob(files, "static/*")
	for _, n := range names {
		b, _ := files.ReadFile(n)
		sum.Write(b)
	}
	s.assets = hex.EncodeToString(sum.Sum(nil))[:10]

	layout := template.Must(template.New("layout.html").Funcs(funcs).ParseFS(files, "templates/layout.html"))
	pages, _ := fs.Glob(files, "templates/*.html")
	for _, p := range pages {
		if name := strings.TrimSuffix(path.Base(p), ".html"); name != "layout" {
			s.pages[name] = template.Must(template.Must(layout.Clone()).ParseFS(files, p))
		}
	}

	if has, err := st.HasUsers(); err == nil && !has {
		s.announceSetup()
	}
	return s
}

func (s *Server) handler() http.Handler {
	_ = mime.AddExtensionType(".webmanifest", "application/manifest+json")
	mux := http.NewServeMux()
	static := http.FileServerFS(files)
	mux.HandleFunc("GET /static/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("v") == s.assets {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		}
		static.ServeHTTP(w, r)
	})

	mux.HandleFunc("GET /livez", livez)
	mux.HandleFunc("GET /healthz", s.healthz)

	public := func(pattern string, h handler) { mux.Handle(pattern, s.handle(h, false, maxForm)) }
	member := func(pattern string, h handler) { mux.Handle(pattern, s.handle(h, true, maxForm)) }

	public("GET /setup", s.setupPage)
	public("POST /setup", s.setup)
	public("GET /login", s.loginPage)
	public("POST /login", s.login)
	public("POST /theme", s.setTheme)
	member("POST /logout", s.logout)
	member("GET /account", s.accountPage)
	member("POST /account/password", s.changePassword)

	// The store checks that these come from the admin.
	member("GET /admin", s.users)
	member("POST /admin/users", s.createUser)
	member("POST /admin/password", s.resetPassword)
	member("POST /admin/delete", s.deleteUser)
	member("GET /admin/links", s.links)
	member("POST /admin/links/stop", s.adminStopLink)
	member("GET /admin/backup", s.backupPage)
	member("POST /admin/backup", s.saveBackup)
	member("POST /admin/backup/run", s.backUpNow)
	member("POST /admin/backup/delete", s.deleteBackup)

	member("GET /{$}", s.library)
	member("GET /recipes/new", s.newRecipe)
	member("POST /recipes", s.saveRecipe)
	member("GET /recipes/{id}", s.recipe)
	member("GET /recipes/{id}/edit", s.editRecipe)
	member("POST /recipes/{id}", s.saveRecipe)
	member("POST /recipes/{id}/delete", s.deleteRecipe)
	member("POST /recipes/{id}/copy", s.copyRecipe)
	member("POST /recipes/{id}/move", s.moveRecipe)
	member("POST /recipes/{id}/give", s.giveRecipe)
	member("GET /recipes/{id}/photo", s.photo)
	member("GET /recipes/{id}/share", s.sharePage)
	member("GET /recipes/{id}/share/file", s.shareFile)
	member("POST /recipes/{id}/link", s.makeLink)
	member("POST /recipes/{id}/link/stop", s.stopLink)

	// For printing from Safari on an iPad; see print.go.
	member("POST /recipes/{id}/print", s.makePrintLink)
	public("GET /print/{token}", s.printPage)
	public("GET /print/{token}/photo", s.printPhoto)

	// Anyone with a link may see these, so they only use what store.Linked returns.
	public("GET /p/{token}", s.publicPage)
	public("GET /p/{token}/photo", s.publicPhoto)
	public("GET /p/{token}/download/{format}", s.publicDownload)

	member("GET /import", s.importPage)
	member("POST /import/url", s.importURL)
	member("POST /import/shared", s.importShared)
	mux.Handle("POST /import/paprika", s.handle(s.importPaprika, true, maxImport))

	member("GET /boxes", s.boxes)
	member("POST /boxes", s.createBox)
	member("POST /box-order", s.orderBoxes) // not under /boxes/, where it could be a box's ID
	member("GET /boxes/{id}", s.box)
	member("POST /boxes/{id}", s.updateBox)
	member("POST /boxes/{id}/delete", s.deleteBox)
	member("POST /boxes/{id}/hide", s.hideBox)
	member("POST /boxes/{id}/members", s.setMember)
	member("POST /boxes/{id}/members/add", s.addMember)
	member("GET /boxes/{id}/export", s.exportBox)

	member("GET /plan", s.plan)
	member("POST /plan", s.addMeal)
	member("POST /plan/{id}/delete", s.deleteMeal)
	member("POST /plan/{id}/move", s.moveMeal)

	member("GET /groceries", s.groceries)
	member("GET /groceries/add", s.chooseGroceries)
	member("POST /groceries", s.addGroceries)
	member("POST /groceries/clear", s.clearGroceries)
	member("POST /groceries/clear/all", s.clearAllGroceries)
	member("POST /groceries/{id}/check", s.checkGrocery)
	member("POST /groceries/share", s.shareList)
	member("POST /groceries/share/stop", s.stopSharingList)
	member("POST /groceries/join", s.joinList)
	member("POST /groceries/leave", s.leaveList)
	member("POST /pantry", s.addPantry)
	member("POST /pantry/delete", s.deletePantry)
	return s.logRequests(mux)
}

// handle wraps a handler with the checks and error pages all of them share.
func (s *Server) handle(h handler, signedIn bool, limit int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", "default-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "same-origin")
		hd.Set("Cache-Control", "private, no-cache")
		if r.Method != http.MethodGet && r.Method != http.MethodHead && !sameOrigin(r) {
			note(w, nil, "came from another site")
			http.Error(w, "This request came from another site.", http.StatusForbidden)
			return
		}
		inner := w
		if rec, ok := w.(*recorder); ok {
			inner = rec.ResponseWriter // lets it close the connection
		}
		r.Body = http.MaxBytesReader(inner, r.Body, limit)

		var u *store.User
		if c, err := r.Cookie(sessionCookie); err == nil {
			u, err = s.store.SessionUser(c.Value)
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				s.fail(w, r, nil, err)
				return
			}
		}
		note(w, u, "")
		if u == nil && signedIn {
			target := "/login"
			if has, err := s.store.HasUsers(); err != nil {
				s.fail(w, r, nil, err)
				return
			} else if !has {
				target = "/setup"
			} else if r.Method == http.MethodGet && r.URL.Path != "/" {
				target += "?next=" + url.QueryEscape(r.URL.RequestURI())
			}
			http.Redirect(w, r, target, http.StatusSeeOther)
			return
		}
		if err := h(w, r, u); err != nil {
			s.fail(w, r, u, err)
		}
	})
}

// sameOrigin rejects form posts made by other sites.
func sameOrigin(r *http.Request) bool {
	switch r.Header.Get("Sec-Fetch-Site") {
	case "same-origin", "none":
		return true
	case "": // plain http, or an old browser
		o := r.Header.Get("Origin")
		if o == "" {
			return true // not a browser
		}
		u, err := url.Parse(o)
		return err == nil && u.Host == r.Host
	}
	return false
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, u *store.User, err error) {
	var invalid store.Invalid
	var tooBig *http.MaxBytesError
	note(w, u, err.Error())
	code, msg := http.StatusInternalServerError, "Something went wrong. The details are in the server's log."
	switch {
	case errors.As(err, &invalid):
		if r.Method == http.MethodPost {
			s.flash(w, "!"+string(invalid))
			http.Redirect(w, r, backTo(r), http.StatusSeeOther)
			return
		}
		code, msg = http.StatusBadRequest, string(invalid)
	case errors.Is(err, store.ErrNotFound):
		code, msg = http.StatusNotFound, "That isn't here. It may have been deleted."
	case errors.Is(err, store.ErrForbidden):
		code, msg = http.StatusForbidden, "Your account isn't allowed to do that."
	case errors.As(err, &tooBig):
		code, msg = http.StatusRequestEntityTooLarge, "That file is too large."
	default:
		s.log.Error("request failed", "method", r.Method, "path", logPath(r), "err", err)
	}
	if rerr := s.render(w, r, u, code, "error", http.StatusText(code), msg); rerr != nil {
		http.Error(w, msg, code)
	}
}

// backTo is the page a form was posted from.
func backTo(r *http.Request) string {
	if u, err := url.Parse(r.Referer()); err == nil && u.Host == r.Host {
		return localPath(u.RequestURI())
	}
	return "/"
}

// localPath guards redirects against leaving the site.
func localPath(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n\t") {
		return "/"
	}
	return p
}

// flash shows a message on the next page. A leading "!" marks an error.
func (s *Server) flash(w http.ResponseWriter, msg string) { s.flashUndo(w, msg, "", "") }

// flashUndo also offers an Undo button, which posts box to the path undo.
func (s *Server) flashUndo(w http.ResponseWriter, msg, undo, box string) {
	v := url.Values{"msg": {msg}}
	if undo != "" {
		v.Set("undo", undo)
		v.Set("box", box)
	}
	http.SetCookie(w, &http.Cookie{Name: flashCookie, Value: v.Encode(), Path: "/", MaxAge: 60, HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

func (s *Server) redirect(w http.ResponseWriter, r *http.Request, to, msg string) error {
	if msg != "" {
		s.flash(w, msg)
	}
	http.Redirect(w, r, to, http.StatusSeeOther)
	return nil
}

// setTheme remembers in this browser whether to use light or dark colors.
// Anything else goes back to following the device.
func (s *Server) setTheme(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	c := &http.Cookie{Name: themeCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode}
	if t := r.PostFormValue("theme"); t == "light" || t == "dark" {
		c.Value, c.MaxAge = t, 365*24*60*60
	}
	http.SetCookie(w, c)
	return s.redirect(w, r, backTo(r), "")
}

type page struct {
	Title    string
	Section  string
	User     *store.User
	Flash    string
	FlashErr string
	Undo     string // where the Undo button posts, if there is one
	UndoBox  string
	Assets   string
	Theme    string // "light", "dark" or "" to follow the device
	D        any
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, u *store.User, code int, name, title string, data any) error {
	p := page{Title: title, User: u, Assets: s.assets, D: data}
	p.Section, _, _ = strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	if c, err := r.Cookie(themeCookie); err == nil && (c.Value == "light" || c.Value == "dark") {
		p.Theme = c.Value
	}
	if c, err := r.Cookie(flashCookie); err == nil {
		v, _ := url.ParseQuery(c.Value)
		msg := v.Get("msg")
		if e, ok := strings.CutPrefix(msg, "!"); ok {
			p.FlashErr = e
		} else {
			p.Flash = msg
			if undo := v.Get("undo"); undo != "" {
				p.Undo, p.UndoBox = localPath(undo), v.Get("box")
			}
		}
		http.SetCookie(w, &http.Cookie{Name: flashCookie, Path: "/", MaxAge: -1})
	}
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout.html", p); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(buf.Len())) // for HEAD
	w.WriteHeader(code)
	_, _ = buf.WriteTo(w)
	return nil
}

func (s *Server) show(w http.ResponseWriter, r *http.Request, u *store.User, name, title string, data any) error {
	return s.render(w, r, u, http.StatusOK, name, title, data)
}

// line is an ingredient or step prepared for display.
type line struct {
	Text    string
	Heading bool
}

var funcs = template.FuncMap{
	"join": strings.Join,
	"lines": func(in []string, scale float64) []line {
		out := make([]line, 0, len(in))
		for _, l := range in {
			if h, ok := strings.CutSuffix(strings.TrimSpace(l), ":"); ok {
				out = append(out, line{h, true})
			} else {
				out = append(out, line{ingredient.Scale(l, scale), false})
			}
		}
		return out
	},
	"stars": func(n int) string { return strings.Repeat("★", n) + strings.Repeat("☆", 5-n) },
	"day":   func(d time.Time, layout string) string { return d.Format(layout) },
	"list":  func(v ...string) []string { return v },
	"num":   ingredient.Format,
	"dict": func(kv ...any) map[string]any {
		m := map[string]any{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	},
}

// limiter slows down password guessing, per email address.
type limiter struct {
	mu   sync.Mutex
	seen map[string][]time.Time
}

const (
	maxAttempts   = 10
	attemptWindow = 15 * time.Minute
	maxTracked    = 10_000 // email addresses remembered at once
)

// allow records an attempt and reports whether it may go ahead.
func (l *limiter) allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	for k, times := range l.seen {
		for len(times) > 0 && now.Sub(times[0]) > attemptWindow {
			times = times[1:]
		}
		if l.seen[k] = times; len(times) == 0 {
			delete(l.seen, k)
		}
	}
	if len(l.seen[key]) >= maxAttempts {
		return false
	}
	if _, known := l.seen[key]; !known && len(l.seen) >= maxTracked {
		l.forgetOldest()
	}
	l.seen[key] = append(l.seen[key], now)
	return true
}

// forgetOldest drops the address that has been quiet the longest. Refusing new
// addresses instead would let a flood of made-up ones lock everybody out.
func (l *limiter) forgetOldest() {
	oldest, when := "", time.Time{}
	for k, times := range l.seen {
		if last := times[len(times)-1]; oldest == "" || last.Before(when) {
			oldest, when = k, last
		}
	}
	delete(l.seen, oldest)
}

func (l *limiter) reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.seen, key)
}
