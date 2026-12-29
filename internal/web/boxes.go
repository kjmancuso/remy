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
	s.event(u, "created a box", "box", id)
	return s.redirect(w, r, "/?box="+id, "")
}

// orderBoxes saves the order of the tabs after one was dragged.
func (s *Server) orderBoxes(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	if err := s.store.OrderBoxes(u, r.PostForm["box"]); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// hideBox hides a box from the person asking, or with hide=false shows it again.
func (s *Server) hideBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.HideBox(u, r.PathValue("id"), r.FormValue("hide") != "false"); err != nil {
		return err
	}
	return s.redirect(w, r, backTo(r), "")
}

func (s *Server) box(w http.ResponseWriter, r *http.Request, u *store.User) error {
	b, err := s.store.Box(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	members, err := s.store.Members(u, b.ID)
	if err != nil {
		return err
	}
	var candidates []store.Member
	if b.IsOwner() {
		if candidates, err = s.store.Candidates(u, b.ID); err != nil {
			return err
		}
	}
	return s.show(w, r, u, "box", b.Name, map[string]any{"Box": b, "Members": members, "Me": u.Email, "Colors": store.Colors,
		"Roles": []string{store.Editor, store.Owner}, "Candidates": candidates})
}

func (s *Server) updateBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	if err := s.store.UpdateBox(u, id, boxFromForm(r)); err != nil {
		return err
	}
	s.event(u, "changed a box", "box", id)
	return s.redirect(w, r, "/boxes/"+id, "Saved.")
}

func (s *Server) deleteBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.DeleteBox(u, r.PathValue("id"), r.FormValue("confirm")); err != nil {
		return err
	}
	s.event(u, "deleted a box", "box", r.PathValue("id"))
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
	if role == "" {
		s.event(u, "removed a box member", "box", id, "email", email)
	} else {
		s.event(u, "changed a box member", "box", id, "email", email, "role", role)
	}
	if role == "" && email == u.Email {
		return s.redirect(w, r, "/boxes", "You left the box.")
	}
	return s.redirect(w, r, "/boxes/"+id, "Saved.")
}

func (s *Server) addMember(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	if err := s.store.AddMember(u, id, r.FormValue("email"), r.FormValue("role")); err != nil {
		return err
	}
	s.event(u, "added a box member", "box", id, "email", r.FormValue("email"), "role", r.FormValue("role"))
	return s.redirect(w, r, "/boxes/"+id, "Added.")
}
