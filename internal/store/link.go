package store

import (
	"crypto/rand"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"
)

// A recipe can have a public link: a page anyone may open who knows its secret.

// MakeLink gives a recipe a public link, or keeps the one it has. The recipe's
// notes are only shown if notes is set, as they may be personal.
func (s *Store) MakeLink(u *User, id string, notes bool) error {
	return s.setLink(u, id, func(r *Recipe) {
		if r.Link == "" {
			r.Link = strings.ToLower(rand.Text())
		}
		r.LinkNotes = notes
	})
}

// StopLink makes a recipe private again. A later link is a different one.
func (s *Store) StopLink(u *User, id string) error {
	return s.setLink(u, id, func(r *Recipe) { r.Link, r.LinkNotes = "", false })
}

func (s *Store) setLink(u *User, id string, change func(*Recipe)) error {
	return s.write(func() error {
		b, r, err := s.editable(u, id)
		if err != nil {
			return err
		}
		rec := r.recipe
		change(&rec)
		return writeJSON(filepath.Join(s.boxPath(b.slug), r.slug+".json"), rec)
	})
}

func (s *Store) linked(token string) (*boxDir, *recipeFile, error) {
	if token == "" { // what recipes without a link have
		return nil, nil, ErrNotFound
	}
	for _, b := range s.boxes {
		for _, r := range b.recipes {
			if r.ok && r.recipe.Link == token {
				return b, r, nil
			}
		}
	}
	return nil, nil, ErrNotFound
}

// Linked returns what the public may see of a recipe. It names each field, so
// that one added to Recipe later stays private until it is added here.
func (s *Store) Linked(token string) (out Recipe, err error) {
	err = s.read(func() error {
		_, f, err := s.linked(token)
		if err != nil {
			return err
		}
		r := f.recipe
		out = Recipe{
			Title: r.Title, Description: r.Description, Servings: r.Servings, PrepTime: r.PrepTime, CookTime: r.CookTime,
			TotalTime: r.TotalTime, Ingredients: r.Ingredients, Directions: r.Directions, Nutrition: r.Nutrition,
			Source: r.Source, SourceURL: r.SourceURL, HasPhoto: f.photo, Updated: r.Updated,
		}
		if r.LinkNotes {
			out.Notes = r.Notes
		}
		return nil
	})
	return out, err
}

func (s *Store) LinkedPhoto(token string) (p *Photo, err error) {
	err = s.read(func() error {
		b, r, err := s.linked(token)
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
