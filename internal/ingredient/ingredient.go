// Package ingredient understands lines like "1 1/2 cups flour, sifted" well
// enough to scale them and to build a grocery list.
package ingredient

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

// A whole number and a fraction may be joined by "and" or "&".
const number = `(?:\d+\s+(?:(?i:and|&)\s+)?\d+/\d+|\d+\s*(?:(?i:and|&)\s*)?[½⅓⅔¼¾⅛⅜⅝⅞⅙⅚⅕]|\d+/\d+|[½⅓⅔¼¾⅛⅜⅝⅞⅙⅚⅕]|\d+(?:[.,]\d+)?|\.\d+)`

var (
	quantityRE = regexp.MustCompile(`^(` + number + `)(?:(\s*[-–—]\s*|\s+to\s+)(` + number + `))?`)
	notAmount  = regexp.MustCompile(`^(?:\s*%|-\s*\pL|\s*["”x×]|\s*inch)`)
	wordRE     = regexp.MustCompile(`^\s*(\pL+)\.?`)
	fluidRE    = regexp.MustCompile(`(?i)^\s*(?:fl\.?|fluid)\s+(?:oz|ounces?)\b\.?`)
	parenRE    = regexp.MustCompile(`^(\s*\(\s*(?:about\s+)?)([^()]*)\)`)
	parens     = regexp.MustCompile(`\s*\([^()]*\)`)
	bulletRE   = regexp.MustCompile(`^[\s•*▢□–-]+`)
)

var vulgar = map[rune]float64{'½': 1. / 2, '⅓': 1. / 3, '⅔': 2. / 3, '¼': 1. / 4, '¾': 3. / 4, '⅛': 1. / 8, '⅜': 3. / 8,
	'⅝': 5. / 8, '⅞': 7. / 8, '⅙': 1. / 6, '⅚': 5. / 6, '⅕': 1. / 5}

type unit struct {
	name, plural string
	measure      bool // a measure such as cups, rather than a container such as cans
}

var units = map[string]unit{}

func init() {
	add := func(measure bool, name, plural string, aliases ...string) {
		for _, a := range append(aliases, name, plural) {
			units[a] = unit{name, plural, measure}
		}
	}
	add(true, "cup", "cups", "c", "C")
	add(true, "tbsp", "tbsp", "T", "tbs", "tbsps", "tablespoon", "tablespoons")
	add(true, "tsp", "tsp", "t", "tsps", "teaspoon", "teaspoons")
	add(true, "fl oz", "fl oz")
	add(true, "oz", "oz", "ounce", "ounces")
	add(true, "lb", "lb", "lbs", "pound", "pounds")
	add(true, "g", "g", "gram", "grams", "gr")
	add(true, "kg", "kg", "kilogram", "kilograms", "kilo", "kilos")
	add(true, "mg", "mg")
	add(true, "ml", "ml", "mL", "milliliter", "milliliters", "millilitre", "millilitres")
	add(true, "dl", "dl")
	add(true, "l", "l", "L", "liter", "liters", "litre", "litres")
	add(true, "pint", "pints", "pt")
	add(true, "quart", "quarts", "qt", "qts")
	add(true, "gallon", "gallons", "gal")
	add(true, "stick", "sticks")
	for _, u := range []string{"clove", "can", "jar", "package", "packet", "bag", "box", "bottle", "bunch", "head",
		"slice", "sprig", "stalk", "piece", "pinch", "dash", "handful", "sheet", "ear", "knob", "tin", "carton"} {
		p := u + "s"
		if strings.HasSuffix(u, "ch") || strings.HasSuffix(u, "sh") || strings.HasSuffix(u, "x") {
			p = u + "es"
		}
		add(false, u, p)
	}
	for _, a := range []string{"pkg", "pkgs"} {
		units[a] = units["package"]
	}
}

var metric = map[string]bool{"g": true, "kg": true, "mg": true, "ml": true, "dl": true, "l": true}

func parseNumber(s string) float64 {
	total := 0.0
	for r, v := range vulgar {
		if strings.ContainsRune(s, r) {
			total += v
			s = strings.ReplaceAll(s, string(r), "")
		}
	}
	for _, f := range strings.Fields(s) {
		if a, b, ok := strings.Cut(f, "/"); ok {
			n, _ := strconv.ParseFloat(a, 64)
			d, _ := strconv.ParseFloat(b, 64)
			if d != 0 {
				total += n / d
			}
			continue
		}
		if a, b, ok := strings.Cut(f, ","); ok { // "1,000" but "1,5"
			if len(b) == 3 {
				f = a + b
			} else {
				f = a + "." + b
			}
		}
		n, _ := strconv.ParseFloat(f, 64)
		total += n
	}
	return total
}

// split separates a leading amount from the rest of a line. hi equals lo when
// the amount is not a range.
func split(line string) (lo, hi float64, sep, rest string, ok bool) {
	line = strings.ReplaceAll(line, "⁄", "/")
	m := quantityRE.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, "", line, false
	}
	rest = line[len(m[0]):]
	lo = parseNumber(m[1])
	hi = lo
	if m[3] != "" {
		hi, sep = parseNumber(m[3]), m[2]
		if hi < 1 && lo >= 1 { // "1-1/2 cups" is one and a half
			lo += hi
			hi, sep = lo, ""
		}
	}
	if lo <= 0 || notAmount.MatchString(rest) { // "00 flour", "2% milk", "9-inch crust"
		return 0, 0, "", line, false
	}
	return lo, hi, sep, rest, true
}

func splitUnit(rest string) (u unit, word, after string, ok bool) {
	if m := fluidRE.FindString(rest); m != "" {
		return units["fl oz"], strings.TrimSpace(m), rest[len(m):], true
	}
	m := wordRE.FindStringSubmatch(rest)
	if m == nil {
		return u, "", rest, false
	}
	if u, ok = units[m[1]]; !ok {
		u, ok = units[strings.ToLower(m[1])]
	}
	if !ok {
		return u, "", rest, false
	}
	return u, m[1], rest[len(m[0]):], true
}

// Format writes a number the way a cook would, such as "1 ½".
func Format(f float64) string {
	whole, frac := math.Modf(f)
	best, glyph := frac, "" // round down to whole
	for r, v := range vulgar {
		if d := math.Abs(frac - v); d < best {
			best, glyph = d, string(r)
		}
	}
	if d := 1 - frac; d < best {
		best, glyph, whole = d, "", whole+1
	}
	if best > 0.02 {
		return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64)
	}
	switch {
	case glyph == "":
		return strconv.FormatFloat(whole, 'f', -1, 64)
	case whole == 0:
		return glyph
	}
	return strconv.FormatFloat(whole, 'f', -1, 64) + " " + glyph
}

func formatFor(f float64, u unit) string {
	if metric[u.name] {
		if f >= 20 {
			return strconv.FormatFloat(math.Round(f), 'f', -1, 64)
		}
		return strconv.FormatFloat(math.Round(f*100)/100, 'f', -1, 64)
	}
	return Format(f)
}

// Scale multiplies the amount in a line. Lines without one are unchanged.
func Scale(line string, by float64) string {
	if by == 1 || by <= 0 {
		return line
	}
	bullet := bulletRE.FindString(line)
	lo, hi, sep, rest, ok := split(line[len(bullet):])
	if !ok {
		return line
	}
	u, word, after, hasUnit := splitUnit(rest)
	out := bullet + formatFor(lo*by, u)
	if sep != "" {
		out += sep + formatFor(hi*by, u)
	}
	if !hasUnit {
		return out + rest
	}
	// Fix the plural only when the unit was written out in full.
	if w := strings.ToLower(word); u.name != u.plural && (w == u.name || w == u.plural) {
		word = u.name
		if hi*by > 1 {
			word = u.plural
		}
	}
	// "1 cup (240 ml)" restates the amount, while "1 can (14 oz)" is a size.
	if m := parenRE.FindStringSubmatch(after); m != nil && u.measure && !strings.Contains(m[2], "each") {
		after = m[1] + Scale(m[2], by) + ")" + after[len(m[0]):]
	}
	gap := " "
	if rest != "" && rest[0] != ' ' { // "200g"
		gap = ""
	}
	return out + gap + word + after
}

// Item is an ingredient line reduced to what you would buy.
type Item struct {
	Quantity float64 // 0 if unspecified; the top of a range
	Unit     string
	Name     string
}

// Words that start a preparation note after a comma. Other commas are part of
// the name, as in "boneless, skinless chicken thighs".
var prep = map[string]bool{}

func init() {
	for _, w := range strings.Fields(`chopped minced diced sliced melted softened divided peeled plus to at or for finely roughly
		coarsely thinly thickly freshly lightly grated cut drained rinsed cubed crushed packed sifted optional room beaten halved
		quartered shredded trimmed seeded cored toasted juiced zested thawed cooked uncooked if about preferably torn as and
		separated chilled cold warm warmed smashed crumbled washed stemmed pitted deveined stems with more very well patted in`) {
		prep[w] = true
	}
}

func Parse(line string) Item {
	line = strings.TrimSpace(bulletRE.ReplaceAllString(line, ""))
	var it Item
	_, hi, _, rest, ok := split(line)
	if ok {
		it.Quantity = hi
		if u, _, after, ok := splitUnit(rest); ok {
			it.Unit, rest = u.name, after
		}
	}
	name := parens.ReplaceAllString(rest, "")
	for i, r := range name {
		if r == ',' || r == ';' {
			if f := strings.Fields(strings.ToLower(name[i+1:])); len(f) == 0 || prep[strings.Trim(f[0], ",.")] {
				name = name[:i]
				break
			}
		}
	}
	name = strings.Join(strings.Fields(strings.Trim(name, " .,")), " ")
	name = strings.TrimPrefix(name, "of ")
	it.Name = strings.TrimSuffix(name, " to taste")
	return it
}

// Amount formats a quantity and unit for a grocery list.
func Amount(q float64, unitName string) string {
	if q == 0 {
		return ""
	}
	u := units[unitName]
	word := unitName
	if q > 1 && u.plural != "" {
		word = u.plural
	}
	return strings.TrimSpace(formatFor(q, u) + " " + word)
}

// Key normalizes a name so that "Onions" and "onion" are the same thing.
func Key(name string) string {
	words := strings.Fields(strings.ToLower(name))
	for i, w := range words {
		words[i] = singular(w)
	}
	return strings.Join(words, " ")
}

func singular(w string) string {
	switch {
	case len(w) < 4 || strings.HasSuffix(w, "ss") || strings.HasSuffix(w, "us"):
		return w
	case strings.HasSuffix(w, "oes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "ies") && len(w) > 5:
		return w[:len(w)-3] + "y"
	}
	return strings.TrimSuffix(w, "s")
}
