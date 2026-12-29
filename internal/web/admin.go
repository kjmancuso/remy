package web

import (
	"net/http"

	"remy/internal/store"
)

func (s *Server) users(w http.ResponseWriter, r *http.Request, u *store.User) error {
	users, err := s.store.Users(u)
	if err != nil {
		return err
	}
	return s.show(w, r, u, "users", "People", users)
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request, u *store.User) error {
	x, err := s.store.CreateUser(u, r.FormValue("name"), r.FormValue("email"), r.FormValue("password"))
	if err != nil {
		return err
	}
	s.event(u, "created an account", "email", x.Email)
	return s.redirect(w, r, "/admin", x.Name+" can now sign in as "+x.Email+". Give them the password you chose.")
}

func (s *Server) resetPassword(w http.ResponseWriter, r *http.Request, u *store.User) error {
	email := r.FormValue("email")
	if err := s.store.ResetPassword(u, email, r.FormValue("password")); err != nil {
		return err
	}
	s.attempts.reset(email)
	s.event(u, "reset a password", "email", email)
	return s.redirect(w, r, "/admin", "Password changed for "+email+". They have been signed out everywhere.")
}

func (s *Server) deleteUser(w http.ResponseWriter, r *http.Request, u *store.User) error {
	x, err := s.store.DeleteUser(u, r.FormValue("email"))
	if err != nil {
		return err
	}
	s.event(u, "removed an account", "email", x.Email)
	return s.redirect(w, r, "/admin", x.Name+" was removed.")
}

// sharedLink is a recipe with its public address.
type sharedLink struct {
	store.Recipe
	URL string
}

func (s *Server) links(w http.ResponseWriter, r *http.Request, u *store.User) error {
	recipes, err := s.store.Links(u)
	if err != nil {
		return err
	}
	var out []sharedLink
	for _, rec := range recipes {
		out = append(out, sharedLink{rec, publicURL(r, rec.Link)})
	}
	return s.show(w, r, u, "links", "Sharing links", out)
}

func (s *Server) adminStopLink(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.FormValue("recipe")
	title, err := s.store.AdminStopLink(u, id)
	if err != nil {
		return err
	}
	s.event(u, "stopped a public link", "recipe", id)
	return s.redirect(w, r, "/admin/links", title+" is no longer shared.")
}
