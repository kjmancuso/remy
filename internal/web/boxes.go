package web

import (
	"net/http"

	"remy/internal/store"
)

func boxFromForm(r *http.Request) store.Box {
	return store.Box{Name: r.FormValue("name"), Keeper: r.FormValue("keeper"), Description: r.FormValue("description"), Color: r.FormValue("color")}
}

func (s *Server) boxes(w http.ResponseWriter, r *http.Request, u *store.User) error {
	boxes, err := s.store.Boxes(u)
	if err != nil {
		return err
	}
	return s.show(w, r, u, "boxes", "Boxes", map[string]any{"Boxes": boxes, "New": store.Box{Color: store.Colors[len(boxes)%len(store.Colors)]}, "Colors": store.Colors})
}

func (s *Server) createBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id, err := s.store.CreateBox(u, boxFromForm(r))
	if err != nil {
		return err
	}
	return s.redirect(w, r, "/?box="+id, "")
}

func (s *Server) box(w http.ResponseWriter, r *http.Request, u *store.User) error {
	return s.showBox(w, r, u, "")
}

func (s *Server) showBox(w http.ResponseWriter, r *http.Request, u *store.User, inviteLink string) error {
	b, err := s.store.Box(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	members, err := s.store.Members(u, b.ID)
	if err != nil {
		return err
	}
	return s.show(w, r, u, "box", b.Name, map[string]any{"Box": b, "Members": members, "Me": u.Email, "Colors": store.Colors,
		"Roles": []string{store.Viewer, store.Editor, store.Owner}, "InviteLink": inviteLink})
}

func (s *Server) updateBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	if err := s.store.UpdateBox(u, id, boxFromForm(r)); err != nil {
		return err
	}
	return s.redirect(w, r, "/boxes/"+id, "Saved.")
}

func (s *Server) deleteBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.DeleteBox(u, r.PathValue("id"), r.FormValue("confirm")); err != nil {
		return err
	}
	return s.redirect(w, r, "/boxes", "The box was moved to the trash folder.")
}

func (s *Server) setMember(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id, email, role := r.PathValue("id"), r.FormValue("email"), r.FormValue("role")
	if r.FormValue("remove") != "" {
		role = ""
	} else if role == "" {
		return store.Invalid("Choose a role.")
	}
	if err := s.store.SetMember(u, id, email, role); err != nil {
		return err
	}
	if role == "" && email == u.Email {
		return s.redirect(w, r, "/boxes", "You left the box.")
	}
	return s.redirect(w, r, "/boxes/"+id, "Saved.")
}

func (s *Server) createInvite(w http.ResponseWriter, r *http.Request, u *store.User) error {
	token, err := s.store.CreateInvite(u, r.PathValue("id"), r.FormValue("role"))
	if err != nil {
		return err
	}
	scheme := "http"
	if isHTTPS(r) {
		scheme = "https"
	}
	// Shown once: only a hash of the token is kept.
	return s.showBox(w, r, u, scheme+"://"+r.Host+"/invite/"+token)
}
