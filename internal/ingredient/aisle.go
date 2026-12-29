package ingredient

import "strings"

const otherAisle = "Other"

// Aisles in the order you would walk them.
var Aisles = []string{"Produce", "Bakery", "Meat & seafood", "Dairy & eggs", "Baking", "Spices & seasonings",
	"Pantry", "Frozen", "Drinks", otherAisle}

var aisleWords = map[string]string{
	"Produce": `apple, apricot, artichoke, arugula, asparagus, avocado, banana, basil, bean sprout, beet, bell pepper, berry, blueberry,
		bok choy, broccoli, brussels sprout, cabbage, carrot, cauliflower, celery, chard, cherry, chile, chili pepper, chive, cilantro, corn,
		cranberry, cucumber, dill, eggplant, fennel, fig, fruit, garlic, ginger, grape, grapefruit, green bean, green onion, herb, jalapeno,
		jalapeño, kale, leek, lemon, lemon juice, lemongrass, lettuce, lime, lime juice, mango, melon, mint, mushroom, nectarine, onion, orange, parsley,
		parsnip, pea, peach, pear, pineapple, plum, poblano, pomegranate, potato, pumpkin, radish, raspberry, rhubarb, rosemary,
		rutabaga, sage, salad, scallion, serrano, shallot, spinach, squash, strawberry, sweet potato, swiss chard, thyme, tomatillo, tomato,
		turnip, watercress, watermelon, yam, zucchini, red pepper, green pepper, yellow pepper`,
	"Bakery": `bagel, baguette, bread, brioche, bun, ciabatta, croissant, naan, pita, roll, sourdough, tortilla`,
	"Meat & seafood": `anchovy, bacon, beef, brisket, chicken, chorizo, clam, cod, crab, duck, fish, ground beef, ground pork, ham, lamb, lobster,
		meatball, mussel, pancetta, pork, prosciutto, rib, salami, salmon, sausage, scallop, shrimp, steak, tilapia, trout, turkey, veal`,
	"Dairy & eggs": `butter, buttermilk, cheddar, cheese, cottage cheese, cream, cream cheese, creme fraiche, crème fraîche, egg, egg white,
		egg yolk, feta, ghee, gruyere, half-and-half, heavy cream, milk, mozzarella, parmesan, pecorino, ricotta, sour cream, yogurt, yoghurt`,
	"Baking": `almond extract, almond flour, baking powder, baking soda, bread flour, brown sugar, cake flour, chocolate, chocolate chip, cocoa,
		cocoa powder, confectioners sugar, corn syrup, cornmeal, cornstarch, corn starch, cream of tartar, evaporated milk, flour, food coloring, gelatin,
		molasses, powdered sugar, shortening, sprinkle, sugar, sweetened condensed milk, condensed milk, vanilla, vanilla extract, yeast`,
	"Spices & seasonings": `allspice, bay leaf, bay leave, black pepper, caraway, cardamom, cayenne, cayenne pepper, celery seed, chili flake, chili powder,
		cinnamon, clove, coriander, cumin, curry powder, dried basil, dried dill, dried oregano, dried parsley, dried rosemary, dried sage, dried thyme,
		fennel seed, garam masala, garlic powder, garlic salt, ground ginger, ground mustard, italian seasoning, mustard powder, nutmeg, onion powder, oregano, paprika,
		pepper, peppercorn, red pepper flake, saffron, salt, seasoning, sesame seed, spice, star anise, turmeric, white pepper`,
	"Pantry": `almond, artichoke heart, barley, bean, beef broth, beef stock, black bean, breadcrumb, broth, bouillon, bulgur, canned tomato, caper, cashew,
		cereal, chicken broth, chicken stock, chickpea, coconut milk, coconut oil, couscous, cracker, crushed tomato, diced tomato, dried bean, farro, fish sauce, hoisin,
		honey, hot sauce, jam, jelly, kidney bean, ketchup, lentil, maple syrup, mayonnaise, mustard, noodle, nut, oat, oil, olive, olive oil, orzo,
		panko, pasta, peanut, peanut butter, pecan, pickle, pine nut, pinto bean, quinoa, raisin, rice, rice vinegar, salsa, sesame oil, soy sauce, spaghetti,
		sriracha, stock, sun-dried tomato, tahini, tomato paste, tomato sauce, tuna, vegetable broth, vegetable oil, vegetable stock, vinegar, walnut,
		white bean, worcestershire, worcestershire sauce`,
	"Frozen": `frozen, ice cream, puff pastry, phyllo`,
	"Drinks": `beer, cider, club soda, coffee, juice, orange juice, red wine, seltzer, soda, sparkling water, tea, tonic, white wine, wine`,
}

var aisleOf = map[string]string{}

func init() {
	for aisle, list := range aisleWords {
		for _, w := range strings.Split(list, ",") {
			aisleOf[Key(w)] = aisle
		}
	}
}

// Aisle guesses where an ingredient is found. The longest phrase wins, so
// "chicken stock" is not meat; among equals the last one does, because the
// noun comes last.
func Aisle(name string) string {
	words := strings.Fields(strings.ReplaceAll(Key(name), ",", " "))
	for i, w := range words {
		words[i] = strings.Trim(w, ".*")
	}
	if len(words) > 0 && words[0] == "frozen" {
		return "Frozen"
	}
	for n := 3; n > 0; n-- {
		for i := len(words) - n; i >= 0; i-- {
			if a, ok := aisleOf[strings.Join(words[i:i+n], " ")]; ok {
				return a
			}
		}
	}
	return otherAisle
}
