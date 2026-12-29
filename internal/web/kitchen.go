package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"remy/internal/ingredient"
	"remy/internal/store"
)

type planDay struct {
	Date  time.Time
	Today bool
	Meals []store.Meal
}

func (d planDay) Key() string { return d.Date.Format(time.DateOnly) }

// weekStart parses a date and returns the Monday on or before it.
func weekStart(s string) time.Time {
	d, err := time.ParseInLocation(time.DateOnly, s, time.Local)
	if err != nil {
		now := time.Now()
		d = time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	}
	return d.AddDate(0, 0, -(int(d.Weekday())+6)%7)
}

func (s *Server) weekMeals(u *store.User, start time.Time) ([]store.Meal, error) {
	return s.store.Meals(u, start.Format(time.DateOnly), start.AddDate(0, 0, 7).Format(time.DateOnly))
}

func (s *Server) plan(w http.ResponseWriter, r *http.Request, u *store.User) error {
	start := weekStart(r.URL.Query().Get("week"))
	meals, err := s.weekMeals(u, start)
	if err != nil {
		return err
	}
	recipes, err := s.store.Recipes(u, store.Filter{})
	if err != nil {
		return err
	}
	today := time.Now().Format(time.DateOnly)
	var days []planDay
	hasRecipes := false
	for i := range 7 {
		d := planDay{Date: start.AddDate(0, 0, i)}
		d.Today = d.Key() == today
		for _, m := range meals {
			if m.Date == d.Key() {
				d.Meals = append(d.Meals, m)
				hasRecipes = hasRecipes || m.RecipeID != ""
			}
		}
		days = append(days, d)
	}
	return s.show(w, r, u, "plan", "Meal plan", map[string]any{
		"Days": days, "Recipes": recipes, "Slots": store.Slots, "HasRecipes": hasRecipes, "Today": today,
		"Week": start.Format(time.DateOnly), "Prev": start.AddDate(0, 0, -7).Format(time.DateOnly), "Next": start.AddDate(0, 0, 7).Format(time.DateOnly),
	})
}

func (s *Server) addMeal(w http.ResponseWriter, r *http.Request, u *store.User) error {
	m := store.Meal{Date: r.FormValue("date"), Slot: r.FormValue("slot"), RecipeID: r.FormValue("recipe"), Title: r.FormValue("title")}
	if err := s.store.AddMeal(u, m); err != nil {
		return err
	}
	return s.redirect(w, r, "/plan?week="+m.Date, "")
}

func (s *Server) deleteMeal(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.DeleteMeal(u, r.PathValue("id")); err != nil {
		return err
	}
	return s.redirect(w, r, backTo(r), "")
}

func (s *Server) moveMeal(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.MoveMeal(u, r.PathValue("id"), r.FormValue("date")); err != nil {
		return err
	}
	return s.redirect(w, r, backTo(r), "")
}

type aisle struct {
	Name  string
	Items []store.Grocery
}

func (s *Server) groceries(w http.ResponseWriter, r *http.Request, u *store.User) error {
	items, err := s.store.Groceries(u)
	if err != nil {
		return err
	}
	pantry, err := s.store.Pantry(u)
	if err != nil {
		return err
	}
	sharing, err := s.store.ListSharing(u)
	if err != nil {
		return err
	}
	var aisles []aisle
	checked := 0
	for _, name := range ingredient.Aisles {
		a := aisle{Name: name}
		for _, g := range items {
			// Anything with an unknown aisle, from a hand edit, goes last.
			if g.Aisle == name || name == ingredient.Aisles[len(ingredient.Aisles)-1] && !slices.Contains(ingredient.Aisles, g.Aisle) {
				a.Items = append(a.Items, g)
				if g.Checked {
					checked++
				}
			}
		}
		if len(a.Items) > 0 {
			aisles = append(aisles, a)
		}
	}
	return s.show(w, r, u, "groceries", "Groceries", map[string]any{"Aisles": aisles, "Checked": checked, "Pantry": pantry, "Sharing": sharing})
}

type choice struct {
	Index  int // position in the form
	Text   string
	Source string
	Have   bool // in the pantry
}

type choiceGroup struct {
	Title   string
	Choices []choice
}

// chooseGroceries lists the ingredients of a recipe, or of a week's plan, to
// pick from.
func (s *Server) chooseGroceries(w http.ResponseWriter, r *http.Request, u *store.User) error {
	q := r.URL.Query()
	scale := parseScale(q.Get("scale"))
	var recipes []store.Recipe
	back := "/plan"
	if id := q.Get("recipe"); id != "" {
		rec, err := s.store.Recipe(u, id)
		if err != nil {
			return err
		}
		recipes, back = append(recipes, rec), "/recipes/"+id
	} else {
		meals, err := s.weekMeals(u, weekStart(q.Get("week")))
		if err != nil {
			return err
		}
		for _, m := range meals {
			if m.RecipeID == "" {
				continue
			}
			rec, err := s.store.Recipe(u, m.RecipeID)
			if err != nil {
				return err
			}
			recipes = append(recipes, rec)
		}
	}
	pantry, err := s.store.Pantry(u)
	if err != nil {
		return err
	}
	have := map[string]bool{"water": true}
	for _, p := range pantry {
		have[ingredient.Key(p)] = true
	}
	var groups []choiceGroup
	n := 0
	for _, rec := range recipes {
		g := choiceGroup{Title: rec.Title}
		for _, l := range rec.Ingredients {
			if strings.HasSuffix(l, ":") {
				continue
			}
			l = ingredient.Scale(l, scale)
			g.Choices = append(g.Choices, choice{n, l, rec.Title, have[ingredient.Key(ingredient.Parse(l).Name)]})
			n++
		}
		if len(g.Choices) > 0 {
			groups = append(groups, g)
		}
	}
	return s.show(w, r, u, "choose", "Add to groceries", map[string]any{"Groups": groups, "Back": back})
}

// addGroceries takes parallel "text" and "source" fields. "pick" lists the
// chosen indexes; the quick-add box sends a single "text" without it.
func (s *Server) addGroceries(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := r.ParseForm(); err != nil {
		return err
	}
	texts, sources, picks := r.PostForm["text"], r.PostForm["source"], r.PostForm["pick"]
	var lines []store.GroceryLine
	for i, t := range texts {
		l := store.GroceryLine{Text: t}
		if len(sources) == len(texts) {
			if !slices.Contains(picks, strconv.Itoa(i)) {
				continue
			}
			l.Source = sources[i]
		}
		if strings.TrimSpace(t) != "" {
			lines = append(lines, l)
		}
	}
	if len(lines) == 0 {
		return store.Invalid("Choose at least one thing to add.")
	}
	if err := s.store.AddGroceries(u, lines); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries", "")
}

func (s *Server) checkGrocery(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.CheckGrocery(u, r.PathValue("id"), r.FormValue("checked") == "true"); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries", "")
}

func (s *Server) clearGroceries(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.ClearCheckedGroceries(u); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries", "")
}

func (s *Server) clearAllGroceries(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.ClearGroceries(u); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries", "")
}

func (s *Server) shareList(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.ShareList(u, r.FormValue("email")); err != nil {
		return err
	}
	s.event(u, "offered to share a grocery list", "email", r.FormValue("email"))
	return s.redirect(w, r, "/groceries", "Shared. They can join from their own Groceries page.")
}

func (s *Server) stopSharingList(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.StopSharingList(u, r.FormValue("email")); err != nil {
		return err
	}
	s.event(u, "stopped sharing a grocery list", "email", r.FormValue("email"))
	return s.redirect(w, r, "/groceries", "Your list is no longer shared with them.")
}

func (s *Server) joinList(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.JoinList(u, r.FormValue("email")); err != nil {
		return err
	}
	s.event(u, "joined a grocery list", "email", r.FormValue("email"))
	return s.redirect(w, r, "/groceries", "You now shop from the same list.")
}

func (s *Server) leaveList(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.LeaveList(u, r.FormValue("email")); err != nil {
		return err
	}
	s.event(u, "left or turned down a grocery list", "email", r.FormValue("email"))
	return s.redirect(w, r, "/groceries", "This is your own list.")
}

func (s *Server) addPantry(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.AddPantry(u, r.FormValue("name")); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries#pantry", "")
}

func (s *Server) deletePantry(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if err := s.store.DeletePantry(u, r.FormValue("name")); err != nil {
		return err
	}
	return s.redirect(w, r, "/groceries#pantry", "")
}
