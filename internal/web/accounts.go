package web

import (
	"net/http"
	"strings"

	"remy/internal/store"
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

func (s *Server) setupPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	has, err := s.store.HasUsers()
	if err != nil {
		return err
	}
	if has {
		return s.redirect(w, r, "/", "")
	}
	return s.show(w, r, nil, "setup", "Welcome", nil)
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	u, err := s.store.Setup(r.FormValue("name"), r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		return err
	}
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
		return store.Invalid("Too many attempts. Wait 15 minutes and try again.")
	}
	u, err := s.store.Authenticate(email, r.FormValue("password"))
	if err != nil {
		return err
	}
	s.attempts.reset(email)
	if err := s.signIn(w, r, u); err != nil {
		return err
	}
	return s.redirect(w, r, localPath(r.FormValue("next")), "")
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	if c, err := r.Cookie(sessionCookie); err == nil {
		if err := s.store.DeleteSession(c.Value); err != nil {
			return err
		}
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1})
	return s.redirect(w, r, "/login", "")
}

func (s *Server) accountPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	return s.show(w, r, u, "account", "Account", nil)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !s.attempts.allow(u.Email) {
		return store.Invalid("Too many attempts. Wait 15 minutes and try again.")
	}
	if _, err := s.store.Authenticate(u.Email, r.FormValue("current")); err != nil {
		return store.Invalid("Your current password isn't right.")
	}
	s.attempts.reset(u.Email)
	if err := s.store.SetPassword(u.Email, r.FormValue("password")); err != nil {
		return err
	}
	if err := s.signIn(w, r, u); err != nil {
		return err
	}
	return s.redirect(w, r, "/account", "Password changed. Other devices have been signed out.")
}

func (s *Server) invitePage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	inv, err := s.store.Invite(r.PathValue("token"))
	if err != nil {
		return err
	}
	return s.show(w, r, u, "invite", "Invitation", map[string]any{"Box": inv.Box, "Role": inv.Role, "Inviter": inv.Inviter, "Token": r.PathValue("token")})
}

func (s *Server) acceptInvite(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token := r.PathValue("token")
	var inv store.Invite
	var err error
	if u != nil {
		inv, err = s.store.AcceptInvite(token, u)
	} else {
		if _, err := s.store.Invite(token); err != nil {
			return err // before spending time on a password hash
		}
		if u, inv, err = s.store.SignUpWithInvite(token, r.FormValue("name"), r.FormValue("email"), r.FormValue("password")); err == nil {
			err = s.signIn(w, r, u)
		}
	}
	if err != nil {
		return err
	}
	return s.redirect(w, r, "/?box="+inv.Box.ID, "You can now open "+inv.Box.Name+".")
}
