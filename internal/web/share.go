package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"remy/internal/importer"
	"remy/internal/photo"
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
	return s.show(w, r, u, "share", "Share "+rec.Title, map[string]any{"R": rec, "Code": code, "URL": publicURL(r, rec.Link)})
}

// publicURL is the full address of a recipe's public page, as this visitor
// reaches Remy.
func publicURL(r *http.Request, token string) string {
	scheme := "http://"
	if isHTTPS(r) {
		scheme = "https://"
	}
	return scheme + r.Host + "/p/" + token
}

// publicImage is the full address of a public recipe's photo, or "".
func publicImage(r *http.Request, rec store.Recipe) string {
	if !rec.HasPhoto {
		return ""
	}
	return publicURL(r, r.PathValue("token")) + "/photo?v=" + strconv.FormatInt(rec.Updated.Unix(), 10)
}

// schemaOf describes a public recipe for other apps.
func schemaOf(r *http.Request, rec store.Recipe) map[string]any {
	return importer.Schema(rec, publicImage(r, rec))
}

const maxPreview = 200 // characters

// previewText sums up a recipe for the card that chat apps show under a link:
// its description or, without one, its ingredients.
func previewText(rec store.Recipe) string {
	text := strings.Join(strings.Fields(rec.Description), " ")
	if text == "" {
		var items []string
		for _, l := range rec.Ingredients {
			if l = strings.TrimSpace(l); l != "" && !strings.HasSuffix(l, ":") { // not a heading
				items = append(items, l)
			}
		}
		text = strings.Join(items, ", ")
	}
	if c := []rune(text); len(c) > maxPreview {
		text = strings.TrimRight(string(c[:maxPreview-1]), " ,") + "…"
	}
	return text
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
		if p, err = withoutMetadata(p); err != nil {
			return err
		}
	}
	b, err := importer.ShareFile(rec, p)
	if err != nil {
		return err
	}
	attach(w, rec.Title+".remy.json", "application/json")
	s.event(u, "downloaded a recipe to share", "recipe", rec.ID, "title", rec.Title, "box", rec.Box.ID)
	_, _ = w.Write(b)
	return nil
}

// attach makes the response a file to save.
func attach(w http.ResponseWriter, name, kind string) {
	name = strings.Map(func(c rune) rune {
		if c < ' ' || strings.ContainsRune(`/\:*?"<>|`, c) {
			return '-'
		}
		return c
	}, name)
	w.Header().Set("Content-Type", kind)
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(name))
}

// withoutMetadata re-encodes a picture that Remy didn't write itself, such as
// one copied into a box folder by hand, which may say where it was taken.
func withoutMetadata(p *store.Photo) (*store.Photo, error) {
	if p == nil || bytes.HasPrefix(p.Full, plainJPEG) && bytes.HasPrefix(p.Thumb, plainJPEG) {
		return p, nil
	}
	return photo.Process(p.Full)
}

// plainJPEG starts a picture written by Go: tables come first, not metadata.
var plainJPEG = []byte{0xff, 0xd8, 0xff, 0xdb}

func (s *Server) makeLink(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id, notes := r.PathValue("id"), r.FormValue("notes") != ""
	if err := s.store.MakeLink(u, id, notes); err != nil {
		return err
	}
	s.event(u, "made a public link", "recipe", id, "notes", notes)
	return s.redirect(w, r, "/recipes/"+id+"/share", "The link is ready to send.")
}

func (s *Server) stopLink(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	if err := s.store.StopLink(u, id); err != nil {
		return err
	}
	s.event(u, "stopped a public link", "recipe", id)
	return s.redirect(w, r, "/recipes/"+id+"/share", "The link no longer works.")
}

// publicPage shows a recipe to anyone who has its link. It ignores who is
// signed in, so that everyone sees the same thing.
func (s *Server) publicPage(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	w.Header().Set("X-Robots-Tag", "noindex")
	rec, err := s.store.Linked(r.PathValue("token"))
	if err != nil {
		return err
	}
	return s.show(w, r, nil, "public", rec.Title, map[string]any{"R": rec, "Path": "/p/" + r.PathValue("token"),
		"Schema": schemaOf(r, rec), "ShareType": importer.ShareType,
		"URL": publicURL(r, r.PathValue("token")), "Image": publicImage(r, rec), "Preview": previewText(rec),
		"Scale": parseScale(r.URL.Query().Get("scale")), "Scales": scales})
}

func (s *Server) publicPhoto(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	w.Header().Set("X-Robots-Tag", "noindex")
	p, err := s.store.LinkedPhoto(r.PathValue("token"))
	if err != nil {
		return err
	}
	if p, err = withoutMetadata(p); err != nil {
		return err
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(p.Full))) // for HEAD
	_, err = w.Write(p.Full)
	return err
}

func (s *Server) publicDownload(w http.ResponseWriter, r *http.Request, _ *store.User) error {
	w.Header().Set("X-Robots-Tag", "noindex")
	token, format := r.PathValue("token"), r.PathValue("format")
	rec, err := s.store.Linked(token)
	if err != nil {
		return err
	}
	switch format {
	case "text":
		attach(w, rec.Title+".txt", "text/plain; charset=utf-8")
		_, err := io.WriteString(w, importer.Text(rec))
		return err
	case "schema":
		b, err := json.MarshalIndent(schemaOf(r, rec), "", "  ")
		if err != nil {
			return err
		}
		attach(w, rec.Title+".schema.json", "application/ld+json")
		_, err = w.Write(b)
		return err
	}
	var p *store.Photo
	if rec.HasPhoto {
		if p, err = s.store.LinkedPhoto(token); err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if p, err = withoutMetadata(p); err != nil {
			return err
		}
	}
	switch format {
	case "remy":
		b, err := importer.ShareFile(rec, p)
		if err != nil {
			return err
		}
		attach(w, rec.Title+".remy.json", "application/json")
		_, err = w.Write(b)
		return err
	case "paprika":
		// Paprika needs an ID. This one stays the same for a link without
		// giving away the recipe's own.
		sum := sha256.Sum256([]byte("paprika " + token))
		rec.ID, rec.Created = hex.EncodeToString(sum[:8]), time.Now()
		var buf bytes.Buffer
		out := importer.NewPaprikaWriter(&buf)
		if err := errors.Join(out.Add(rec, p), out.Close()); err != nil {
			return err
		}
		attach(w, rec.Title+".paprikarecipes", "application/zip")
		_, err := buf.WriteTo(w)
		return err
	}
	return store.ErrNotFound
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
