package ingredient

import "testing"

func TestScale(t *testing.T) {
	for _, c := range []struct {
		in   string
		by   float64
		want string
	}{
		{"1 cup flour", 2, "2 cups flour"},
		{"2 cups flour", 0.5, "1 cup flour"},
		{"1 1/2 cups sugar", 2, "3 cups sugar"},
		{"1½ cups sugar", 3, "4 ½ cups sugar"},
		{"1-1/2 cups milk", 2, "3 cups milk"},
		{"1 and 3/4 cups (420ml) milk", 2, "3 ½ cups (840ml) milk"},
		{"1 And 1/2 cups berries", 0.5, "¾ cup berries"},
		{"1 & 1/2 cups milk", 2, "3 cups milk"},
		{"1 and ½ cups milk", 2, "3 cups milk"},
		{"1 and 1/2 to 2 cups milk", 2, "3 to 4 cups milk"},
		{"1 egg and 1/2 cup milk", 2, "2 egg and 1/2 cup milk"},
		{"2 andouille sausages", 2, "4 andouille sausages"},
		{"1/3 cup oil", 2, "⅔ cup oil"},
		{"3 eggs", 0.5, "1 ½ eggs"},
		{"2-3 carrots", 2, "4-6 carrots"},
		{"2 to 3 carrots", 2, "4 to 6 carrots"},
		{"200g butter", 1.5, "300g butter"},
		{"1 cup (240 ml) milk", 2, "2 cups (480 ml) milk"},
		{"1 (14 oz) can tomatoes", 2, "2 (14 oz) can tomatoes"},
		{"1 can (14 oz) tomatoes", 2, "2 cans (14 oz) tomatoes"},
		{"9-inch pie crust", 2, "9-inch pie crust"},
		{"2% milk", 2, "2% milk"},
		{"00 flour", 2, "00 flour"},
		{"2 tomatoes", 2, "4 tomatoes"},
		{"Salt to taste", 2, "Salt to taste"},
		{"1 cup flour", 1, "1 cup flour"},
		{"- 1 cup flour", 2, "- 2 cups flour"},
		{"", 2, ""},
	} {
		if got := Scale(c.in, c.by); got != c.want {
			t.Errorf("Scale(%q, %v) = %q, want %q", c.in, c.by, got, c.want)
		}
	}
}

func TestParse(t *testing.T) {
	for in, want := range map[string]Item{
		"1 1/2 cups all-purpose flour, sifted":   {1.5, "cup", "all-purpose flour"},
		"1 and 3/4 cups (420ml) milk":            {1.75, "cup", "milk"},
		"2 Tbsp. olive oil":                      {2, "tbsp", "olive oil"},
		"1 T sugar":                              {1, "tbsp", "sugar"},
		"1 t salt":                               {1, "tsp", "salt"},
		"8 fl oz cream":                          {8, "fl oz", "cream"},
		"1 lb boneless, skinless chicken thighs": {1, "lb", "boneless, skinless chicken thighs"},
		"3 cloves of garlic, minced":             {3, "clove", "garlic"},
		"2-3 carrots (about 200 g), peeled":      {3, "", "carrots"},
		"Salt to taste":                          {0, "", "Salt"},
		"1 (14 oz) can diced tomatoes":           {1, "", "can diced tomatoes"},
		"• 4 large eggs":                         {4, "", "large eggs"},
		"1,000 g water":                          {1000, "g", "water"},
	} {
		if got := Parse(in); got != want {
			t.Errorf("Parse(%q) = %+v, want %+v", in, got, want)
		}
	}
}

func TestAisle(t *testing.T) {
	for in, want := range map[string]string{
		"chicken stock": "Pantry", "boneless, skinless chicken thighs": "Meat & seafood", "Black Pepper": "Spices & seasonings",
		"red bell pepper": "Produce", "large eggs": "Dairy & eggs", "tomatoes": "Produce", "berries": "Produce", "butter": "Dairy & eggs",
		"peanut butter": "Pantry", "frozen peas": "Frozen", "paper towels": "Other", "garlic": "Produce", "garlic powder": "Spices & seasonings",
		"all-purpose flour": "Baking", "bay leaves": "Spices & seasonings", "": "Other",
	} {
		if got := Aisle(in); got != want {
			t.Errorf("Aisle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestKey(t *testing.T) {
	for a, b := range map[string]string{"Onions": "onion", "tomatoes": "tomato", "Cherries": "cherry"} {
		if Key(a) != Key(b) {
			t.Errorf("Key(%q)=%q, Key(%q)=%q", a, Key(a), b, Key(b))
		}
	}
}
