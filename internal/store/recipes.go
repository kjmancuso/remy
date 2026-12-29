package store

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

type Recipe struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description,omitempty"`
	Categories  []string  `json:"categories,omitempty"`
	Rating      int       `json:"rating,omitempty"` // 1 to 5; 0 is unrated
	Servings    string    `json:"servings,omitempty"`
	PrepTime    string    `json:"prep_time,omitempty"`
	CookTime    string    `json:"cook_time,omitempty"`
	TotalTime   string    `json:"total_time,omitempty"`
	Ingredients []string  `json:"ingredients"` // an entry ending in ":" is a heading
	Directions  []string  `json:"directions"`  // likewise
	Notes       string    `json:"notes,omitempty"`
	Nutrition   string    `json:"nutrition,omitempty"`
	Source      string    `json:"source,omitempty"`
	SourceURL   string    `json:"source_url,omitempty"`
	Origin      string    `json:"origin,omitempty"`   // box this was first copied from
	GivenBy     string    `json:"given_by,omitempty"` // name of the person who gave it to this box
	Link        string    `json:"link,omitempty"`     // secret in the address of its public page, if it has one
	LinkNotes   bool      `json:"link_notes,omitempty"`
	Created     time.Time `json:"created"`
	Updated     time.Time `json:"updated"`

	// Filled in on read.
	Box      Box  `json:"-"`
	HasPhoto bool `json:"-"`
}

func (r Recipe) CanEdit() bool { return r.Box.CanEdit() }

// Photo is a processed picture: JPEG at display and thumbnail size.
type Photo struct{ Full, Thumb []byte }

type Filter struct {
	BoxID    string // empty means every box the user hasn't hidden
	Search   string
	Category string
	Sort     string // "title" (default), "newest", "rating"
}

var photoExts = []string{".jpg", ".thumb.jpg"}

func cleanLines(in []string) []string {
	out := []string{}
	for _, l := range in {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func (r *Recipe) clean() error {
	for _, f := range []*string{&r.Title, &r.Description, &r.Notes, &r.Nutrition, &r.Source,
		&r.SourceURL, &r.Servings, &r.PrepTime, &r.CookTime, &r.TotalTime, &r.Origin, &r.GivenBy} {
		*f = strings.TrimSpace(strings.ReplaceAll(*f, "\r\n", "\n"))
	}
	if r.Title == "" {
		return Invalid("Give the recipe a title.")
	}
	r.Ingredients, r.Directions = cleanLines(r.Ingredients), cleanLines(r.Directions)
	r.Categories = cleanLines(r.Categories)
	slices.SortFunc(r.Categories, foldCompare)
	r.Categories = slices.CompactFunc(r.Categories, strings.EqualFold)
	r.Rating = min(max(r.Rating, 0), 5)
	return nil
}

func foldCompare(a, b string) int { return cmp.Compare(strings.ToLower(a), strings.ToLower(b)) }

func (r *recipeFile) view(box Box) Recipe {
	v := r.recipe
	v.Box, v.HasPhoto = box, r.photo
	v.Rating = min(max(v.Rating, 0), 5) // may have been edited by hand
	return v
}

func (r Recipe) matches(words []string) bool {
	text := strings.ToLower(strings.Join([]string{r.Title, r.Description, r.Notes, r.Source, r.Box.Keeper,
		strings.Join(r.Categories, "\n"), strings.Join(r.Ingredients, "\n")}, "\n"))
	for _, w := range words {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}

func (s *Store) Recipes(u *User, f Filter) (out []Recipe, err error) {
	words := strings.Fields(strings.ToLower(f.Search))
	err = s.read(func() error {
		k, err := s.loadKitchen(u)
		if err != nil {
			return err
		}
		for id := range s.boxes {
			b, err := s.box(u, id)
			if err != nil || f.BoxID != "" && f.BoxID != id || f.BoxID == "" && slices.Contains(k.Hidden, id) {
				continue
			}
			box := b.view(b.meta.roleOf(u))
			for _, file := range b.recipes {
				if !file.ok {
					continue
				}
				r := file.view(box)
				inCategory := f.Category == "" || slices.ContainsFunc(r.Categories, func(c string) bool { return strings.EqualFold(c, f.Category) })
				if inCategory && r.matches(words) {
					out = append(out, r)
				}
			}
		}
		return nil
	})
	slices.SortFunc(out, func(a, b Recipe) int {
		first := 0
		switch f.Sort {
		case "newest":
			first = b.Created.Compare(a.Created)
		case "rating":
			first = cmp.Compare(b.Rating, a.Rating)
		}
		return cmp.Or(first, foldCompare(a.Title, b.Title), cmp.Compare(a.ID, b.ID))
	})
	return out, err
}

// Categories lists the categories in use, in one box or (boxID "") all that
// aren't hidden.
func (s *Store) Categories(u *User, boxID string) ([]string, error) {
	recipes, err := s.Recipes(u, Filter{BoxID: boxID})
	var out []string
	for _, r := range recipes {
		out = append(out, r.Categories...)
	}
	slices.SortFunc(out, foldCompare)
	return slices.CompactFunc(out, strings.EqualFold), err
}

func (s *Store) recipe(u *User, id string) (*boxDir, *recipeFile, error) {
	for boxID := range s.boxes {
		b, err := s.box(u, boxID)
		if err != nil {
			continue
		}
		for _, r := range b.recipes {
			if r.ok && r.recipe.ID == id {
				return b, r, nil
			}
		}
	}
	return nil, nil, ErrNotFound
}

func (s *Store) editable(u *User, id string) (*boxDir, *recipeFile, error) {
	b, r, err := s.recipe(u, id)
	if err == nil {
		_, err = s.box(u, b.slug, Owner, Editor)
	}
	return b, r, err
}

func (s *Store) Recipe(u *User, id string) (out Recipe, err error) {
	err = s.read(func() error {
		b, r, err := s.recipe(u, id)
		if err == nil {
			out = r.view(b.view(b.meta.roleOf(u)))
		}
		return err
	})
	return out, err
}

func (s *Store) savePhoto(dir, slug string, p *Photo) error {
	if p == nil {
		return nil
	}
	if err := writeFile(filepath.Join(dir, slug+".thumb.jpg"), p.Thumb); err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, slug+".jpg"), p.Full)
}

// addRecipe writes a new recipe file into a box.
func (s *Store) addRecipe(boxID string, r Recipe, p *Photo) (string, error) {
	if err := r.clean(); err != nil {
		return "", err
	}
	now := time.Now().UTC().Truncate(time.Second)
	r.ID, r.Updated = newID(), now
	r.Link, r.LinkNotes = "", false // a copy is private until someone says otherwise
	if r.Created.IsZero() {
		r.Created = now
	}
	dir := s.boxPath(boxID)
	slug := freeSlug(dir, slugify(r.Title, "recipe"), ".json")
	if err := writeJSON(filepath.Join(dir, slug+".json"), r); err != nil {
		return "", err
	}
	return r.ID, s.savePhoto(dir, slug, p)
}

func (s *Store) CreateRecipe(u *User, boxID string, r Recipe, p *Photo) (id string, err error) {
	err = s.write(func() error {
		if _, err := s.box(u, boxID, Owner, Editor); err != nil {
			return err
		}
		id, err = s.addRecipe(boxID, r, p)
		return err
	})
	return id, err
}

// UpdateRecipe saves r into the box boxID, moving and renaming its files if
// the box or title changed. A nil photo leaves the current one alone unless
// removePhoto is set.
func (s *Store) UpdateRecipe(u *User, boxID string, r Recipe, p *Photo, removePhoto bool) error {
	if err := r.clean(); err != nil {
		return err
	}
	return s.write(func() error {
		b, old, err := s.editable(u, r.ID)
		if err != nil {
			return err
		}
		if _, err := s.box(u, boxID, Owner, Editor); err != nil {
			return err
		}
		r.Origin, r.GivenBy, r.Created = old.recipe.Origin, old.recipe.GivenBy, old.recipe.Created
		r.Link, r.LinkNotes = old.recipe.Link, old.recipe.LinkNotes
		r.Updated = time.Now().UTC().Truncate(time.Second)

		to, slug := s.boxPath(boxID), old.slug
		if boxID != b.slug || r.Title != old.recipe.Title {
			if base := slugify(r.Title, "recipe"); boxID != b.slug || base != slug {
				if slug, err = s.relocate(b, old, boxID, base); err != nil {
					return err
				}
			}
		}
		if err := writeJSON(filepath.Join(to, slug+".json"), r); err != nil {
			return err
		}
		if removePhoto && p == nil {
			for _, ext := range photoExts {
				if err := os.Remove(filepath.Join(to, slug+ext)); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
		}
		return s.savePhoto(to, slug, p)
	})
}

// relocate moves a recipe's files into a box under a free name based on base.
func (s *Store) relocate(from *boxDir, r *recipeFile, toBox, base string) (slug string, err error) {
	src, dst := s.boxPath(from.slug), s.boxPath(toBox)
	slug = freeSlug(dst, base, ".json")
	// The recipe file goes first: if this is interrupted, the recipe is still
	// whole and has one copy.
	for _, ext := range append([]string{".json"}, photoExts...) {
		err := os.Rename(filepath.Join(src, r.slug+ext), filepath.Join(dst, slug+ext))
		if err != nil && !(ext != ".json" && errors.Is(err, fs.ErrNotExist)) {
			return "", err
		}
	}
	return slug, nil
}

// MoveRecipe puts a recipe in another box and returns the box it was in. The
// user must be able to change both.
func (s *Store) MoveRecipe(u *User, id, toBox string) (from string, err error) {
	err = s.write(func() error {
		b, r, err := s.editable(u, id)
		if err != nil {
			return err
		}
		if _, err := s.box(u, toBox, Owner, Editor); err != nil {
			return err
		}
		if from = b.slug; from == toBox {
			return Invalid(r.recipe.Title + " is already in that box.")
		}
		_, err = s.relocate(b, r, toBox, slugify(r.recipe.Title, "recipe"))
		return err
	})
	return from, err
}

// GiveRecipe hands a recipe over to a box that the user can't change
// themselves, and returns the box it was in. It is theirs to give if they can
// change it now; afterwards only the members of the other box can.
func (s *Store) GiveRecipe(u *User, id, toBox string) (from string, err error) {
	err = s.write(func() error {
		b, r, err := s.editable(u, id)
		if err != nil {
			return err
		}
		to, err := s.box(u, toBox)
		if err != nil {
			return err
		}
		if to.meta.roleOf(u) != Viewer {
			return Invalid("You can change that box yourself, so move the recipe instead.")
		}
		slug, err := s.relocate(b, r, toBox, slugify(r.recipe.Title, "recipe"))
		if err != nil {
			return err
		}
		from = b.slug
		given := r.recipe
		given.GivenBy, given.Updated = u.Name, time.Now().UTC().Truncate(time.Second)
		given.Link, given.LinkNotes = "", false // whether it is public is now up to them
		return writeJSON(filepath.Join(s.boxPath(toBox), slug+".json"), given)
	})
	return from, err
}

// DeleteRecipe moves a recipe and its photo to the trash.
func (s *Store) DeleteRecipe(u *User, id string) error {
	return s.write(func() error {
		b, r, err := s.editable(u, id)
		if err != nil {
			return err
		}
		when := trashStamp()
		for _, ext := range append([]string{".json"}, photoExts...) {
			err := s.toTrash(filepath.Join(s.boxPath(b.slug), r.slug+ext), when)
			if err != nil && !(ext != ".json" && errors.Is(err, fs.ErrNotExist)) {
				return err
			}
		}
		return nil
	})
}

// CopyRecipe duplicates a recipe into another box, remembering whose box it
// first came from. The original only needs to be readable.
func (s *Store) CopyRecipe(u *User, id, toBox string) (newID string, err error) {
	err = s.write(func() error {
		b, src, err := s.recipe(u, id)
		if err != nil {
			return err
		}
		if _, err := s.box(u, toBox, Owner, Editor); err != nil {
			return err
		}
		r := src.recipe
		if r.Origin == "" && toBox != b.slug {
			r.Origin = b.meta.Label()
		}
		r.Created, r.GivenBy = time.Time{}, ""
		var p *Photo
		if src.photo {
			if p, err = s.loadPhoto(b.slug, src.slug); err != nil {
				return err
			}
		}
		newID, err = s.addRecipe(toBox, r, p)
		return err
	})
	return newID, err
}

func (s *Store) loadPhoto(boxID, slug string) (*Photo, error) {
	full, err := os.ReadFile(filepath.Join(s.boxPath(boxID), slug+".jpg"))
	if err != nil {
		return nil, err
	}
	thumb, err := os.ReadFile(filepath.Join(s.boxPath(boxID), slug+".thumb.jpg"))
	if errors.Is(err, fs.ErrNotExist) { // a .jpg dropped in by hand
		thumb, err = full, nil
	}
	return &Photo{full, thumb}, err
}

func (s *Store) Photo(u *User, id string) (p *Photo, err error) {
	err = s.read(func() error {
		b, r, err := s.recipe(u, id)
		if err != nil {
			return err
		}
		if !r.photo {
			return ErrNotFound
		}
		p, err = s.loadPhoto(b.slug, r.slug)
		if errors.Is(err, fs.ErrNotExist) {
			return ErrNotFound
		}
		return err
	})
	return p, err
}
