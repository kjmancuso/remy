package store

import (
	"cmp"
	"errors"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"remy/internal/ingredient"
)

// Slots are the meals of a day, in order.
var Slots = []string{"Breakfast", "Lunch", "Dinner", "Snack"}

type Meal struct {
	ID       string `json:"id"`
	Date     string `json:"date"` // YYYY-MM-DD
	Slot     string `json:"slot"`
	Title    string `json:"title"`
	RecipeID string `json:"recipe_id,omitempty"` // empty for a plain note
}

type Grocery struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Quantity float64  `json:"quantity,omitempty"` // 0 means unspecified
	Unit     string   `json:"unit,omitempty"`
	Aisle    string   `json:"aisle"`
	For      []string `json:"for,omitempty"` // recipes that need it
	Checked  bool     `json:"checked"`
}

func (g Grocery) Amount() string { return ingredient.Amount(g.Quantity, g.Unit) }

// GroceryLine is one ingredient line to put on the list, and why.
type GroceryLine struct{ Text, Source string }

// kitchen is one person's kitchen/<id>.json.
type kitchen struct {
	Meals     []Meal    `json:"meals"`
	Groceries []Grocery `json:"groceries"`
	Pantry    []string  `json:"pantry"`          // always on hand
	Boxes     []string  `json:"boxes,omitempty"` // IDs, in the order this person put them
}

func (s *Store) kitchenPath(u *User) string { return filepath.Join(s.dir, "kitchen", u.ID+".json") }

func (s *Store) loadKitchen(u *User) (*kitchen, error) {
	k := &kitchen{}
	if err := readJSON(s.kitchenPath(u), k); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return k, nil
}

func (s *Store) editKitchen(u *User, fn func(*kitchen) error) error {
	return s.write(func() error {
		k, err := s.loadKitchen(u)
		if err != nil {
			return err
		}
		if err := fn(k); err != nil {
			return err
		}
		return writeJSON(s.kitchenPath(u), k)
	})
}

// Meals returns the plan for from <= date < to. Meals whose recipe is gone
// keep their title but lose the link.
func (s *Store) Meals(u *User, from, to string) (out []Meal, err error) {
	err = s.read(func() error {
		k, err := s.loadKitchen(u)
		if err != nil {
			return err
		}
		for _, m := range k.Meals {
			if m.Date < from || m.Date >= to {
				continue
			}
			if m.RecipeID != "" {
				if _, r, err := s.recipe(u, m.RecipeID); err == nil {
					m.Title = r.recipe.Title
				} else {
					m.RecipeID = ""
				}
			}
			out = append(out, m)
		}
		return nil
	})
	slices.SortStableFunc(out, func(a, b Meal) int {
		return cmp.Or(cmp.Compare(a.Date, b.Date), cmp.Compare(slices.Index(Slots, a.Slot), slices.Index(Slots, b.Slot)))
	})
	return out, err
}

func (s *Store) AddMeal(u *User, m Meal) error {
	if _, err := time.Parse(time.DateOnly, m.Date); err != nil {
		return Invalid("Choose a day.")
	}
	if !slices.Contains(Slots, m.Slot) {
		return Invalid("Choose a meal.")
	}
	return s.editKitchen(u, func(k *kitchen) error {
		if m.RecipeID != "" {
			_, r, err := s.recipe(u, m.RecipeID)
			if err != nil {
				return err
			}
			m.Title = r.recipe.Title
		}
		if m.Title = strings.TrimSpace(m.Title); m.Title == "" {
			return Invalid("Choose a recipe or type a note.")
		}
		m.ID = newID()
		k.Meals = append(k.Meals, m)
		return nil
	})
}

func (s *Store) DeleteMeal(u *User, id string) error {
	return s.editKitchen(u, func(k *kitchen) error {
		n := len(k.Meals)
		k.Meals = slices.DeleteFunc(k.Meals, func(m Meal) bool { return m.ID == id })
		if len(k.Meals) == n {
			return ErrNotFound
		}
		return nil
	})
}

func (s *Store) Groceries(u *User) (out []Grocery, err error) {
	err = s.read(func() error {
		k, err := s.loadKitchen(u)
		if err == nil {
			out = k.Groceries
		}
		return err
	})
	slices.SortStableFunc(out, func(a, b Grocery) int { return foldCompare(a.Name, b.Name) })
	return out, err
}

// AddGroceries adds lines to the list, summing with an unchecked item when the
// ingredient and unit are the same.
func (s *Store) AddGroceries(u *User, lines []GroceryLine) error {
	return s.editKitchen(u, func(k *kitchen) error {
		for _, l := range lines {
			it := ingredient.Parse(l.Text)
			if it.Name == "" {
				continue
			}
			i := slices.IndexFunc(k.Groceries, func(g Grocery) bool {
				return !g.Checked && g.Unit == it.Unit && (g.Quantity == 0) == (it.Quantity == 0) &&
					ingredient.Key(g.Name) == ingredient.Key(it.Name)
			})
			if i < 0 {
				k.Groceries = append(k.Groceries, Grocery{ID: newID(), Name: it.Name, Unit: it.Unit, Aisle: ingredient.Aisle(it.Name)})
				i = len(k.Groceries) - 1
			}
			g := &k.Groceries[i]
			g.Quantity += it.Quantity
			if l.Source != "" && !slices.Contains(g.For, l.Source) {
				g.For = append(g.For, l.Source)
			}
		}
		return nil
	})
}

func (s *Store) CheckGrocery(u *User, id string, checked bool) error {
	return s.editKitchen(u, func(k *kitchen) error {
		i := slices.IndexFunc(k.Groceries, func(g Grocery) bool { return g.ID == id })
		if i < 0 {
			return ErrNotFound
		}
		k.Groceries[i].Checked = checked
		return nil
	})
}

func (s *Store) ClearCheckedGroceries(u *User) error {
	return s.editKitchen(u, func(k *kitchen) error {
		k.Groceries = slices.DeleteFunc(k.Groceries, func(g Grocery) bool { return g.Checked })
		return nil
	})
}

// Pantry lists staples, which are left off grocery lists by default.
func (s *Store) Pantry(u *User) (out []string, err error) {
	err = s.read(func() error {
		k, err := s.loadKitchen(u)
		if err == nil {
			out = k.Pantry
		}
		return err
	})
	return out, err
}

func (s *Store) AddPantry(u *User, name string) error {
	if name = strings.TrimSpace(name); name == "" {
		return Invalid("Type the name of a staple.")
	}
	return s.editKitchen(u, func(k *kitchen) error {
		if !slices.ContainsFunc(k.Pantry, func(p string) bool { return ingredient.Key(p) == ingredient.Key(name) }) {
			k.Pantry = append(k.Pantry, name)
			slices.SortFunc(k.Pantry, foldCompare)
		}
		return nil
	})
}

func (s *Store) DeletePantry(u *User, name string) error {
	return s.editKitchen(u, func(k *kitchen) error {
		k.Pantry = slices.DeleteFunc(k.Pantry, func(p string) bool { return p == name })
		return nil
	})
}
