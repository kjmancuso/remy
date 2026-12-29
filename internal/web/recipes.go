package web

import (
	"bytes"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"remy/internal/importer"
	"remy/internal/photo"
	"remy/internal/store"
)

func (s *Server) library(w http.ResponseWriter, r *http.Request, u *store.User) error {
	q := r.URL.Query()
	if q.Has("view") {
		return s.setView(w, r, q)
	}
	view, _ := r.Cookie(viewCookie)
	f := store.Filter{BoxID: q.Get("box"), Search: strings.TrimSpace(q.Get("q")), Category: q.Get("category"), Sort: q.Get("sort")}
	boxes, err := s.store.Boxes(u)
	if err != nil {
		return err
	}
	var current *store.Box
	total, hidden := 0, false
	var tabs []store.Box
	for i, b := range boxes {
		if b.ID == f.BoxID {
			current = &boxes[i]
		}
		if b.Hidden {
			hidden = true
		} else {
			total += b.Recipes
		}
		if !b.Hidden || b.ID == f.BoxID { // an open box has a tab
			tabs = append(tabs, b)
		}
	}
	if f.BoxID != "" && current == nil {
		return store.ErrNotFound
	}
	recipes, err := s.store.Recipes(u, f)
	if err != nil {
		return err
	}
	cats, err := s.store.Categories(u, f.BoxID)
	if err != nil {
		return err
	}
	targets, err := s.store.GiveTargets(u)
	if err != nil {
		return err
	}
	owners := map[string]string{} // of boxes that recipes can be given to
	for _, t := range targets {
		owners[t.BoxID] = t.Owners
	}
	title := "Recipes"
	if current != nil {
		title = current.Name
	}
	return s.show(w, r, u, "library", title, map[string]any{
		"Boxes": tabs, "SomeHidden": hidden && current == nil, "Box": current, "Total": total, "Recipes": recipes, "Categories": cats, "Filter": f, "Owners": owners,
		"Filtered": f.Search != "" || f.Category != "",
		"List":     view != nil && view.Value == "list", "CardsURL": viewURL(q, "cards"), "ListURL": viewURL(q, "list"),
	})
}

// viewURL is the library page with the query q, switched to a view.
func viewURL(q url.Values, view string) string {
	q = maps.Clone(q)
	q.Set("view", view)
	return "/?" + q.Encode()
}

// setView remembers in this browser whether to show recipes as cards or a list,
// then returns to the same page without the view in its address.
func (s *Server) setView(w http.ResponseWriter, r *http.Request, q url.Values) error {
	c := &http.Cookie{Name: viewCookie, Path: "/", MaxAge: -1, HttpOnly: true, Secure: isHTTPS(r), SameSite: http.SameSiteLaxMode}
	if q.Get("view") == "list" {
		c.Value, c.MaxAge = "list", 365*24*60*60
	}
	http.SetCookie(w, c)
	q.Del("view")
	to := "/"
	if len(q) > 0 {
		to += "?" + q.Encode()
	}
	return s.redirect(w, r, to, "")
}

func (s *Server) editableBoxes(u *store.User) ([]store.Box, error) {
	boxes, err := s.store.Boxes(u)
	var out []store.Box
	for _, b := range boxes {
		if b.CanEdit() {
			out = append(out, b)
		}
	}
	return out, err
}

var scales = []float64{0.5, 1, 2, 3} // offered on a recipe's page

func parseScale(s string) float64 {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || !(f > 0 && f <= 100) {
		return 1
	}
	return f
}

func (s *Server) recipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	boxes, err := s.editableBoxes(u)
	if err != nil {
		return err
	}
	var moveTo []store.Box
	for _, b := range boxes {
		if rec.CanEdit() && b.ID != rec.Box.ID {
			moveTo = append(moveTo, b)
		}
	}
	var giveTo []store.GiveTarget
	if rec.CanEdit() {
		if giveTo, err = s.store.GiveTargets(u); err != nil {
			return err
		}
	}
	return s.show(w, r, u, "recipe", rec.Title, map[string]any{
		"GiveTo": giveTo,
		"MoveTo": moveTo,
		"R":      rec, "Boxes": boxes, "Scale": parseScale(r.URL.Query().Get("scale")), "Scales": scales,
		"Slots": store.Slots, "Today": time.Now().Format(time.DateOnly),
	})
}

// form is the data behind the recipe editor.
type form struct {
	R        store.Recipe
	BoxID    string
	Boxes    []store.Box
	PhotoURL string // picture to download on saving
	Error    string
	Notice   string
}

func (s *Server) showForm(w http.ResponseWriter, r *http.Request, u *store.User, f form) error {
	var err error
	if f.Boxes, err = s.editableBoxes(u); err != nil {
		return err
	}
	if len(f.Boxes) == 0 {
		return s.redirect(w, r, "/boxes", "!Make a box first, so there is somewhere to put the recipe.")
	}
	title, code := "Add a recipe", http.StatusOK
	if f.R.ID != "" {
		title = "Edit " + f.R.Title
	}
	if f.Error != "" {
		code = http.StatusUnprocessableEntity
	}
	return s.render(w, r, u, code, "edit", title, f)
}

func (s *Server) newRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	return s.showForm(w, r, u, form{BoxID: r.URL.Query().Get("box")})
}

func (s *Server) editRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	if !rec.CanEdit() {
		return store.ErrForbidden
	}
	return s.showForm(w, r, u, form{R: rec, BoxID: rec.Box.ID})
}

func (s *Server) saveRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := r.ParseMultipartForm(8 << 20); err != nil && !errors.Is(err, http.ErrNotMultipart) {
		return err
	}
	split := func(name, sep string) []string {
		return strings.Split(strings.ReplaceAll(r.FormValue(name), "\r\n", "\n"), sep)
	}
	rating, _ := strconv.Atoi(r.FormValue("rating"))
	f := form{BoxID: r.FormValue("box"), PhotoURL: r.FormValue("photo_url"), R: store.Recipe{
		ID: r.PathValue("id"), Title: r.FormValue("title"), Description: r.FormValue("description"),
		Ingredients: split("ingredients", "\n"), Directions: split("directions", "\n"), Notes: r.FormValue("notes"),
		Nutrition: r.FormValue("nutrition"), Source: r.FormValue("source"), SourceURL: r.FormValue("source_url"),
		Servings: r.FormValue("servings"), PrepTime: r.FormValue("prep_time"), CookTime: r.FormValue("cook_time"),
		TotalTime: r.FormValue("total_time"), Rating: rating, Categories: split("categories", ","),
	}}

	var pic *store.Photo
	warning := ""
	file, _, err := r.FormFile("photo")
	switch {
	case err == nil:
		defer file.Close()
		b, err := io.ReadAll(file)
		if err != nil {
			return err
		}
		if pic, err = photo.Process(b); err != nil {
			f.Error = "The recipe isn't saved yet: " + err.Error() + "."
			return s.showForm(w, r, u, f)
		}
	case f.PhotoURL != "" && r.FormValue("remove_photo") == "":
		b, err := s.fetch.Image(r.Context(), f.PhotoURL)
		if err == nil {
			pic, err = photo.Process(b)
		}
		if err != nil {
			s.log.Warn("photo download failed", "url", logURL(f.PhotoURL), "err", err)
			warning = "!Saved, but the photo couldn't be downloaded."
		}
	}

	id := f.R.ID
	if id == "" {
		id, err = s.store.CreateRecipe(u, f.BoxID, f.R, pic)
	} else {
		err = s.store.UpdateRecipe(u, f.BoxID, f.R, pic, r.FormValue("remove_photo") != "")
	}
	var invalid store.Invalid
	if errors.As(err, &invalid) {
		f.Error = string(invalid)
		return s.showForm(w, r, u, f)
	}
	if err != nil {
		return err
	}
	verb := "changed a recipe"
	if f.R.ID == "" {
		verb = "added a recipe"
	}
	s.event(u, verb, "recipe", id, "title", f.R.Title, "box", f.BoxID)
	return s.redirect(w, r, "/recipes/"+id, warning)
}

func (s *Server) deleteRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	rec, err := s.store.Recipe(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	if err := s.store.DeleteRecipe(u, rec.ID); err != nil {
		return err
	}
	s.event(u, "deleted a recipe", "recipe", rec.ID, "title", rec.Title, "box", rec.Box.ID)
	msg := rec.Title + " was moved to the trash folder."
	if r.FormValue("stay") != "" { // undoing a copy
		return s.redirect(w, r, backTo(r), msg)
	}
	return s.redirect(w, r, "/?box="+rec.Box.ID, msg)
}

func (s *Server) copyRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id, err := s.store.CopyRecipe(u, r.PathValue("id"), r.FormValue("box"))
	if err != nil {
		return err
	}
	rec, err := s.store.Recipe(u, id)
	if err != nil {
		return err
	}
	s.event(u, "copied a recipe", "from", r.PathValue("id"), "recipe", id, "title", rec.Title, "box", rec.Box.ID)
	if r.FormValue("stay") != "" { // dragged onto a box
		s.flashUndo(w, rec.Title+" was copied to "+rec.Box.Label()+".", "/recipes/"+id+"/delete", "")
		return s.redirect(w, r, backTo(r), "")
	}
	return s.redirect(w, r, "/recipes/"+id, "This is your copy, in "+rec.Box.Name+". Changing it leaves the original alone.")
}

func (s *Server) moveRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	from, err := s.store.MoveRecipe(u, id, r.FormValue("box"))
	if err != nil {
		return err
	}
	rec, err := s.store.Recipe(u, id)
	if err != nil {
		return err
	}
	s.event(u, "moved a recipe", "recipe", id, "title", rec.Title, "from", from, "box", rec.Box.ID)
	s.flashUndo(w, rec.Title+" was moved to "+rec.Box.Label()+".", "/recipes/"+id+"/move", from)
	return s.redirect(w, r, backTo(r), "")
}

// giveRecipe has no Undo: the recipe is now someone else's.
func (s *Server) giveRecipe(w http.ResponseWriter, r *http.Request, u *store.User) error {
	id := r.PathValue("id")
	from, err := s.store.GiveRecipe(u, id, r.FormValue("box"))
	if err != nil {
		return err
	}
	rec, err := s.store.Recipe(u, id)
	if err != nil {
		return err
	}
	s.event(u, "gave a recipe away", "recipe", id, "title", rec.Title, "from", from, "box", rec.Box.ID)
	return s.redirect(w, r, backTo(r), rec.Title+" was given to "+rec.Box.Label()+".")
}

func (s *Server) photo(w http.ResponseWriter, r *http.Request, u *store.User) error {
	p, err := s.store.Photo(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	b := p.Full
	if r.URL.Query().Has("thumb") {
		b = p.Thumb
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b))
	return nil
}

func (s *Server) importPage(w http.ResponseWriter, r *http.Request, u *store.User) error {
	boxes, err := s.editableBoxes(u)
	if err != nil {
		return err
	}
	return s.show(w, r, u, "import", "Import recipes", map[string]any{"Boxes": boxes, "BoxID": r.URL.Query().Get("box")})
}

func (s *Server) importURL(w http.ResponseWriter, r *http.Request, u *store.User) error {
	addr := strings.TrimSpace(r.FormValue("url"))
	if addr != "" && !strings.Contains(addr, "://") {
		addr = "https://" + addr
	}
	rec, img, err := s.fetch.Page(r.Context(), addr)
	f := form{R: rec, BoxID: r.FormValue("box"), PhotoURL: img}
	s.event(u, "fetched a web page to import", "url", logURL(addr), "found", err == nil, "title", rec.Title)
	switch {
	case errors.Is(err, importer.ErrNoRecipe):
		f.Notice = "That page doesn't publish its recipe in a form Remy can read. The title and link are filled in; paste the rest."
	case err != nil:
		return store.Invalid("Import failed: " + err.Error() + ". You can still add the recipe by hand.")
	default:
		f.Notice = "Check that everything came through, then save."
	}
	return s.showForm(w, r, u, f)
}

func (s *Server) importPaprika(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		return err
	}
	defer r.MultipartForm.RemoveAll()
	box, err := s.store.Box(u, r.FormValue("box"))
	if err != nil {
		return err
	}
	if !box.CanEdit() {
		return store.ErrForbidden
	}
	file, head, err := r.FormFile("file")
	if err != nil {
		return store.Invalid("Choose a .paprikarecipes file.")
	}
	defer file.Close()
	start := time.Now()
	n, problems, err := importer.Paprika(file, head.Size, func(rec store.Recipe, p *store.Photo) error {
		_, err := s.store.CreateRecipe(u, box.ID, rec, p)
		return err
	})
	s.event(u, "imported a Paprika file", "box", box.ID, "bytes", head.Size, "recipes", n, "problems", len(problems), "ms", time.Since(start).Milliseconds())
	for _, p := range problems[:min(len(problems), 20)] {
		s.log.Warn("import problem", "box", box.ID, "problem", p)
	}
	if err != nil {
		s.log.Error("import stopped early", "box", box.ID, "err", err)
	}
	if err != nil && n == 0 && len(problems) == 0 {
		return store.Invalid("Import failed: " + err.Error() + ".")
	}
	return s.show(w, r, u, "imported", "Import finished", map[string]any{"Box": box, "Count": n, "Problems": problems, "Err": err})
}

func (s *Server) exportBox(w http.ResponseWriter, r *http.Request, u *store.User) error {
	box, err := s.store.Box(u, r.PathValue("id"))
	if err != nil {
		return err
	}
	recipes, err := s.store.Recipes(u, store.Filter{BoxID: box.ID})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+url.PathEscape(box.ID)+".paprikarecipes")
	out := importer.NewPaprikaWriter(w)
	for _, rec := range recipes {
		var p *store.Photo
		if rec.HasPhoto {
			if p, err = s.store.Photo(u, rec.ID); err != nil && !errors.Is(err, store.ErrNotFound) {
				break
			}
		}
		if err = out.Add(rec, p); err != nil {
			break
		}
	}
	if err == nil {
		err = out.Close()
	}
	if err != nil {
		// Part of the file is already sent; cut the connection so that the
		// download fails instead of looking complete.
		s.log.Error("export failed", "user", u.Email, "box", box.ID, "err", err)
		panic(http.ErrAbortHandler)
	}
	s.event(u, "exported a box", "box", box.ID, "recipes", len(recipes))
	return nil
}
