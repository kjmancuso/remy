package web

import (
	"crypto/subtle"
	"net/http"
	"strings"

	"remy/internal/store"
	"remy/internal/version"
)

func isHTTPS(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

func (s *Server) signIn(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token, err := s.store.CreateSession(u)
	if err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(store.SessionTTL.Seconds()),
		HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode})
	return nil
}

func (s *Server) announceSetup() {
	s.announce.Do(func() {
		s.log.Info("to create the first account, open Remy and enter this setup code", "code", s.setupCode)
	})
}

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	has, err := s.store.HasUsers()
	if err != nil {
		return err
	}
	if has {
		return s.redirect(w, r, "/", "")
	}
	s.announceSetup()
	return s.show(w, r, nil, "setup", "Welcome", nil)
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	code := strings.ToUpper(strings.TrimSpace(r.FormValue("code")))
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.setupCode)) != 1 {
		s.log.Warn("wrong setup code", "ip", clientIP(r))
		return store.Invalid("That setup code isn't right. It is in Remy's log, and changes each time Remy starts.")
	}
	u, err := s.store.Setup(r.FormValue("name"), r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		return err
	}
	s.event(u, "created the first account")
	if err := s.signIn(w, r, u); err != nil {
		return err
	}
	return s.redirect(w, r, "/", "")
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if u != nil {
		return s.redirect(w, r, "/", "")
	}
	return s.show(w, r, nil, "login", "Sign in", r.URL.Query().Get("next"))
}

func (s *Server) login(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	email := strings.ToLower(strings.TrimSpace(r.FormValue("email")))
	if len(email) > 254 || !s.attempts.allow(email) {
		s.log.Warn("sign-in blocked after too many attempts", "email", typedEmail(email), "ip", clientIP(r))
		return store.Invalid("Too many attempts. Wait 15 minutes and try again.")
	}
	u, err := s.store.Authenticate(email, r.FormValue("password"))
	if err != nil {
		s.log.Warn("sign-in failed", "email", typedEmail(email), "ip", clientIP(r))
		return err
	}
	s.attempts.reset(email)
	if err := s.signIn(w, r, u); err != nil {
		return err
	}
	s.event(u, "signed in", "ip", clientIP(r))
	return s.redirect(w, r, localPath(r.FormValue("next")), "")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.store.DeleteSession(c.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	s.event(u, "signed out")
	return s.redirect(w, r, "/login", "")
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	return s.show(w, r, u, "account", "Account", version.Current)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !s.attempts.allow(u.Email) {
		return store.Invalid("Too many attempts. Wait 15 minutes and try again.")
	}
	me, err := s.store.Authenticate(u.Email, r.FormValue("current"))
	if err != nil {
		s.log.Warn("password change refused: wrong current password", "user", u.Email, "ip", clientIP(r))
		return store.Invalid("Your current password isn't right.")
	}
	s.attempts.reset(u.Email)
	if me, err = s.store.ChangePassword(me, r.FormValue("password")); err != nil {
		return err
	}
	if err := s.signIn(w, r, me); err != nil {
		return err
	}
	s.event(u, "changed their password")
	return s.redirect(w, r, "/account", "Password changed. Other devices have been signed out.")
}
