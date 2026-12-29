package web

import (
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"remy/internal/importer"
	"remy/internal/store"
)

// sharePage offers a recipe to people who use another Remy.
func (s *Server) sharePage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	code, err := importer.ShareCode(rec)
	if err != nil {
		return err
	}
	return s.show(w, r, u, "share", "Share "+rec.Title, map[string]any{"R": rec, "Code": code})
}

func (s *Server) shareFile(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	var p *store.Photo
	if rec.HasPhoto {
		if p, err = s.store.Photo(u, rec.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	b, err := importer.ShareFile(rec, p)
	if err != nil {
		return err
	}
	name := strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '-'
		}
		return c
	}, rec.Title)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name+".remy.json"))
	s.event(u, "downloaded a recipe to share", "recipe", rec.ID, "title", rec.Title, "box", rec.Box.ID)
	_, _ = w.Write(b)
	return nil
}

func (s *Server) importShared(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return err
	}
	defer r.MultipartForm.RemoveAll()
	in := []byte(r.FormValue("code"))
	if file, _, err := r.FormFile("file"); err == nil {
		defer file.Close()
		if in, err = io.ReadAll(file); err != nil {
			return err
		}
	} else if strings.TrimSpace(string(in)) == "" {
		return store.Invalid("Paste a share code or choose a file.")
	}
	rec, pic, warning, err := importer.Shared(in)
	if err != nil {
		return store.Invalid("Import failed: " + err.Error() + ".")
	}
	id, err := s.store.CreateRecipe(u, r.FormValue("box"), rec, pic)
	if err != nil {
		return err
	}
	s.event(u, "imported a shared recipe", "recipe", id, "title", rec.Title, "box", r.FormValue("box"), "photo", pic != nil)
	msg := "Imported. This copy is yours to change."
	if warning != "" {
		msg = "!Imported, but " + warning + "."
	}
	return s.redirect(w, r, "/recipes/"+id, msg)
}
