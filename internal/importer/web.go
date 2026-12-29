package importer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/charset"

	"remy/internal/store"
)

// ErrNoRecipe means the page loaded but does not describe its recipe in the
// schema.org format that most recipe sites publish.
var ErrNoRecipe = errors.New("no recipe data found on that page")

// Page reads a recipe from a web page and returns it with its picture's URL.
// With ErrNoRecipe, the recipe still has the page's title and address.
func (f *Fetcher) Page(ctx context.Context, pageURL string) (store.Recipe, string, error) {
	b, res, err := f.get(ctx, pageURL, "text/html,application/xhtml+xml", 10<<20)
	if err != nil {
		return store.Recipe{}, "", err
	}
	r, err := charset.NewReader(bytes.NewReader(b), res.Header.Get("Content-Type"))
	if err != nil {
		return store.Recipe{}, "", err
	}
	doc, err := xhtml.Parse(r)
	if err != nil {
		return store.Recipe{}, "", err
	}
	rec, img, err := parsePage(doc, res.Request.URL)
	if full, ok := f.fromRemy(ctx, doc, res.Request.URL); ok {
		return full, img, nil
	}
	return rec, img, err
}

// fromRemy reads the share file that another Remy's shared page links to. It
// has what schema.org has no place for, such as headings among the ingredients.
func (f *Fetcher) fromRemy(ctx context.Context, doc *xhtml.Node, base *url.URL) (rec store.Recipe, ok bool) {
	for n := range doc.Descendants() {
		if n.Type != xhtml.ElementNode || n.Data != "link" || attr(n, "rel") != "alternate" || attr(n, "type") != ShareType {
			continue
		}
		u, err := base.Parse(attr(n, "href"))
		if err != nil || u.Host != base.Host || u.Scheme != base.Scheme {
			return rec, false
		}
		b, _, err := f.get(ctx, u.String(), ShareType, 40<<20)
		if err != nil {
			return rec, false
		}
		rec, _, _, err = Shared(b)
		return rec, err == nil
	}
	return rec, false
}

func parsePage(doc *xhtml.Node, base *url.URL) (store.Recipe, string, error) {
	fallback := store.Recipe{SourceURL: base.String(), Source: strings.TrimPrefix(base.Hostname(), "www.")}
	var found map[string]any
	remy := false
	for n := range doc.Descendants() {
		if n.Type != xhtml.ElementNode {
			continue
		}
		switch n.Data {
		case "title":
			if fallback.Title == "" && n.FirstChild != nil {
				fallback.Title = oneLine(n.FirstChild.Data)
			}
		case "meta":
			if attr(n, "property") == "og:site_name" && attr(n, "content") != "" {
				fallback.Source = oneLine(attr(n, "content"))
			}
			remy = remy || attr(n, "name") == "generator" && attr(n, "content") == "Remy"
		case "script":
			if found == nil && n.FirstChild != nil && strings.Contains(strings.ToLower(attr(n, "type")), "ld+json") {
				found = findRecipe(decodeLD(n.FirstChild.Data), 0)
			}
		}
	}
	if found == nil {
		return fallback, "", ErrNoRecipe
	}
	r := fromLD(found)
	r.Source, r.SourceURL = fallback.Source, fallback.SourceURL
	if remy {
		// The page's address is a secret link, not where the recipe comes from.
		r.Source, r.SourceURL = "", ""
		if from, ok := found["isBasedOn"].(map[string]any); ok {
			r.Source, r.SourceURL = oneLine(str(from["name"])), str(from["url"])
		}
	}
	if r.Title == "" {
		r.Title = fallback.Title
	}
	img := imageURL(found["image"])
	if u, err := base.Parse(img); err == nil && img != "" {
		img = u.String()
	}
	return r, img, nil
}

func attr(n *xhtml.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

// decodeLD parses JSON-LD, tolerating the raw line breaks inside strings that
// many sites emit.
func decodeLD(s string) any {
	var v any
	if json.Unmarshal([]byte(s), &v) == nil {
		return v
	}
	s = strings.Map(func(r rune) rune {
		if r < ' ' {
			return ' '
		}
		return r
	}, s)
	if json.Unmarshal([]byte(s), &v) != nil {
		return nil
	}
	return v
}

func findRecipe(v any, depth int) map[string]any {
	if depth > 6 {
		return nil
	}
	switch v := v.(type) {
	case []any:
		for _, e := range v {
			if m := findRecipe(e, depth+1); m != nil {
				return m
			}
		}
	case map[string]any:
		if isType(v, "Recipe") {
			return v
		}
		for _, k := range []string{"@graph", "mainEntity", "mainEntityOfPage", "itemListElement", "item"} {
			if m := findRecipe(v[k], depth+1); m != nil {
				return m
			}
		}
	}
	return nil
}

func isType(m map[string]any, want string) bool {
	for _, t := range list(m["@type"]) {
		if s, _ := t.(string); s == want || strings.HasSuffix(s, "/"+want) {
			return true
		}
	}
	return false
}

func list(v any) []any {
	switch v := v.(type) {
	case nil:
		return nil
	case []any:
		return v
	}
	return []any{v}
}

func fromLD(m map[string]any) store.Recipe {
	r := store.Recipe{
		Title:       oneLine(str(m["name"])),
		Description: plain(str(m["description"])),
		PrepTime:    duration(str(m["prepTime"])),
		CookTime:    duration(str(m["cookTime"])),
		TotalTime:   duration(str(m["totalTime"])),
		Directions:  steps(m["recipeInstructions"]),
	}
	ingredients := m["recipeIngredient"]
	if ingredients == nil {
		ingredients = m["ingredients"] // older name
	}
	for _, i := range list(ingredients) {
		for _, l := range lines(str(i)) {
			r.Ingredients = append(r.Ingredients, oneLine(l))
		}
	}
	// Often both "4" and "4 servings": keep the most descriptive.
	for _, y := range list(m["recipeYield"]) {
		if s := oneLine(str(y)); len(s) > len(r.Servings) {
			r.Servings = s
		}
	}
	for _, k := range []string{"recipeCategory", "recipeCuisine"} {
		for _, c := range list(m[k]) {
			for _, s := range strings.Split(str(c), ",") {
				if s = oneLine(s); s != "" {
					r.Categories = append(r.Categories, s)
				}
			}
		}
	}
	if n, ok := m["nutrition"].(map[string]any); ok {
		var parts []string
		for _, f := range nutrition {
			if s := oneLine(str(n[f[0]])); s != "" {
				parts = append(parts, f[1]+": "+s)
			}
		}
		r.Nutrition = strings.Join(parts, "\n")
	}
	return r
}

// nutrition pairs schema.org's names with the ones Remy shows.
var nutrition = [][2]string{{"calories", "Calories"}, {"fatContent", "Fat"}, {"saturatedFatContent", "Saturated fat"},
	{"carbohydrateContent", "Carbohydrates"}, {"fiberContent", "Fiber"}, {"sugarContent", "Sugar"},
	{"proteinContent", "Protein"}, {"sodiumContent", "Sodium"}, {"cholesterolContent", "Cholesterol"}}

func str(v any) string {
	switch v := v.(type) {
	case string:
		return v
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	case []any:
		if len(v) > 0 {
			return str(v[0])
		}
	case map[string]any:
		for _, k := range []string{"text", "name", "@value"} {
			if s := str(v[k]); s != "" {
				return s
			}
		}
	}
	return ""
}

// steps flattens instructions, which may be text, a list, or named sections.
func steps(v any) []string {
	var out []string
	for _, e := range list(v) {
		m, ok := e.(map[string]any)
		if !ok {
			out = append(out, lines(str(e))...)
			continue
		}
		if items := m["itemListElement"]; items != nil {
			if name := oneLine(str(m["name"])); name != "" && isType(m, "HowToSection") {
				out = append(out, strings.TrimSuffix(name, ":")+":")
			}
			out = append(out, steps(items)...)
			continue
		}
		out = append(out, lines(str(m))...)
	}
	return out
}

func imageURL(v any) string {
	for _, e := range list(v) {
		switch e := e.(type) {
		case string:
			return e
		case map[string]any:
			if s := str(e["url"]); s != "" {
				return s
			}
			return str(e["contentUrl"])
		}
	}
	return ""
}

var durationRE = regexp.MustCompile(`^P(?:(\d+)D)?(?:T(?:(\d+)H)?(?:(\d+)M)?(?:[\d.]+S)?)?$`)

// duration turns "PT1H30M" into "1 hr 30 min".
func duration(s string) string {
	s = strings.TrimSpace(s)
	m := durationRE.FindStringSubmatch(s)
	if m == nil {
		return oneLine(s)
	}
	n := func(i int) int { v, _ := strconv.Atoi(m[i]); return v }
	mins := n(1)*24*60 + n(2)*60 + n(3)
	switch h, mm := mins/60, mins%60; {
	case mins == 0:
		return ""
	case h == 0:
		return fmt.Sprintf("%d min", mm)
	case mm == 0:
		return fmt.Sprintf("%d hr", h)
	default:
		return fmt.Sprintf("%d hr %d min", h, mm)
	}
}

// plain removes HTML from a string, keeping line breaks where blocks end.
func plain(s string) string {
	s = html.UnescapeString(s)
	if strings.ContainsRune(s, '<') {
		var sb strings.Builder
		z := xhtml.NewTokenizer(strings.NewReader(s))
	loop:
		for {
			switch z.Next() {
			case xhtml.ErrorToken:
				break loop
			case xhtml.TextToken:
				sb.WriteString(z.Token().Data)
			case xhtml.StartTagToken, xhtml.EndTagToken, xhtml.SelfClosingTagToken:
				switch z.Token().Data {
				case "br", "p", "li", "ol", "ul", "div", "h1", "h2", "h3", "h4":
					sb.WriteByte('\n')
				}
			}
		}
		s = sb.String()
	}
	return strings.Join(splitLines(html.UnescapeString(s)), "\n")
}

func lines(s string) []string { return splitLines(plain(s)) }

func splitLines(s string) []string {
	var out []string
	for _, l := range strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' }) {
		if l = strings.Join(strings.Fields(l), " "); l != "" {
			out = append(out, l)
		}
	}
	return out
}

func oneLine(s string) string { return strings.Join(strings.Fields(plain(s)), " ") }
