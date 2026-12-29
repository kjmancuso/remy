package importer

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"remy/internal/store"
)

// Schema describes a recipe in schema.org's terms, ready to be made into
// JSON-LD. Other apps, and older versions of Remy, read this from a page. What
// doesn't fit the format is left out rather than bent into shape.
func Schema(r store.Recipe, imageURL string) map[string]any {
	m := map[string]any{"@context": "https://schema.org", "@type": "Recipe", "name": r.Title}
	set := func(key, value string) {
		if value != "" {
			m[key] = value
		}
	}
	set("description", r.Description)
	set("recipeYield", r.Servings)
	set("prepTime", isoDuration(r.PrepTime))
	set("cookTime", isoDuration(r.CookTime))
	set("totalTime", isoDuration(r.TotalTime))
	if imageURL != "" {
		m["image"] = []string{imageURL}
	}

	ingredients := []string{}
	for _, i := range r.Ingredients {
		if !strings.HasSuffix(i, ":") { // not a heading
			ingredients = append(ingredients, i)
		}
	}
	m["recipeIngredient"] = ingredients

	steps := []any{}
	var section map[string]any
	for _, d := range r.Directions {
		if name, ok := strings.CutSuffix(d, ":"); ok {
			section = map[string]any{"@type": "HowToSection", "name": name, "itemListElement": []any{}}
			steps = append(steps, section)
			continue
		}
		step := map[string]any{"@type": "HowToStep", "text": d}
		if section == nil {
			steps = append(steps, step)
		} else {
			section["itemListElement"] = append(section["itemListElement"].([]any), step)
		}
	}
	m["recipeInstructions"] = steps

	facts := map[string]any{}
	for _, l := range strings.Split(r.Nutrition, "\n") {
		label, value, _ := strings.Cut(l, ":")
		for _, f := range nutrition {
			if value = strings.TrimSpace(value); value != "" && strings.EqualFold(strings.TrimSpace(label), f[1]) {
				facts[f[0]] = value
			}
		}
	}
	if len(facts) > 0 {
		facts["@type"] = "NutritionInformation"
		m["nutrition"] = facts
	}

	from := map[string]any{"@type": "CreativeWork"}
	if r.Source != "" {
		from["name"] = r.Source
	}
	if strings.HasPrefix(r.SourceURL, "http://") || strings.HasPrefix(r.SourceURL, "https://") {
		from["url"] = r.SourceURL
	}
	if len(from) > 1 {
		m["isBasedOn"] = from
	}
	return m
}

var timeRE = regexp.MustCompile(`^(?i)(?:(\d{1,4})\s*(?:h|hrs?|hours?)\.?)?\s*(?:and\s+)?(?:(\d{1,4})\s*(?:m|mins?|minutes?)\.?)?$`)

// isoDuration turns "1 hr 30 min" into "PT1H30M", and what it can't read
// exactly, such as "overnight", into nothing.
func isoDuration(s string) string {
	m := timeRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return ""
	}
	h, _ := strconv.Atoi(m[1])
	mins, _ := strconv.Atoi(m[2])
	switch {
	case h == 0 && mins == 0:
		return ""
	case mins == 0:
		return fmt.Sprintf("PT%dH", h)
	case h == 0:
		return fmt.Sprintf("PT%dM", mins)
	}
	return fmt.Sprintf("PT%dH%dM", h, mins)
}
