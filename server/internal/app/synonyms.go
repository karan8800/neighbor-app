package app

import (
	"sort"
	"strings"
)

// Search vocabulary: Hindi/Hinglish ↔ English words that mean the same thing to a shopper. Each group is
// one "concept"; a query word that belongs to a group matches products, dishes, items and services that
// use any other word of the group ("doodh" finds "Amul Milk"; "charger" finds "mobile charjer"). Words
// are compared in their normalised Hinglish form (see normWord), so spelling variants like
// "aata/atta/ata" or "pyaaz/pyaz/pyaj" collapse before the lookup.
//
// Keep groups small and literal. Add a word only when a customer would type it expecting the other.
var synonymGroups = [][]string{
	// staples
	{"atta", "aata", "flour", "wheat flour", "gehu"},
	{"maida", "refined flour"},
	{"besan", "gram flour"},
	{"suji", "sooji", "rava", "semolina"},
	{"chawal", "chaval", "rice"},
	{"dal", "daal", "lentil", "lentils", "pulses"},
	{"rajma", "kidney beans"},
	{"chana", "chickpea", "chickpeas", "chole"},
	{"chini", "cheeni", "shakkar", "sugar"},
	{"gur", "jaggery"},
	{"namak", "salt"},
	{"tel", "oil", "cooking oil"},
	{"ghee", "clarified butter"},
	{"makhan", "butter"},
	{"masala", "spice", "spices"},
	{"haldi", "turmeric"},
	{"mirch", "mirchi", "chilli", "chili", "chilly"},
	{"dhaniya", "coriander"},
	{"jeera", "cumin"},
	{"sarson", "mustard"},
	{"adrak", "ginger"},
	{"lahsun", "lasun", "garlic"},
	// dairy, bakery
	{"doodh", "dudh", "milk"},
	{"dahi", "curd", "yogurt", "yoghurt"},
	{"paneer", "cottage cheese"},
	{"anda", "ande", "egg", "eggs"},
	{"bread", "double roti", "pav"},
	{"roti", "chapati", "phulka"},
	// fruit & veg
	{"sabzi", "sabji", "vegetable", "vegetables", "veggies"},
	{"phal", "fruit", "fruits"},
	{"aloo", "alu", "potato", "potatoes"},
	{"pyaaz", "pyaz", "pyaj", "onion", "onions"},
	{"tamatar", "tomato", "tomatoes"},
	{"kela", "banana", "bananas"},
	{"seb", "apple", "apples"},
	{"aam", "mango", "mangoes"},
	{"nimbu", "lemon", "lime"},
	{"gobi", "gobhi", "cauliflower"},
	{"patta gobi", "cabbage"},
	{"bhindi", "okra", "lady finger", "ladies finger"},
	{"palak", "spinach"},
	{"matar", "peas"},
	{"gajar", "carrot"},
	{"kheera", "cucumber"},
	{"shimla mirch", "capsicum", "bell pepper"},
	{"baingan", "brinjal", "eggplant"},
	{"nariyal", "coconut"},
	// snacks & drinks
	{"chai", "tea"},
	{"coffee", "kaafi", "kofi"},
	{"pani", "paani", "water", "water bottle"},
	{"cold drink", "soft drink", "soda", "thanda"},
	{"juice", "ras"},
	{"biscuit", "biscuits", "cookies"},
	{"namkeen", "bhujia", "mixture"},
	{"chips", "wafers"},
	{"chocolate", "chaklet"},
	{"mithai", "sweets", "sweet"},
	{"ice cream", "icecream", "kulfi"},
	{"maggi", "noodles", "instant noodles"},
	// meat
	{"chicken", "murga", "murgi"},
	{"mutton", "bakra", "goat meat"},
	{"machli", "machhli", "fish"},
	{"jhinga", "prawn", "prawns", "shrimp"},
	// home & personal care
	{"sabun", "saabun", "soap"},
	{"surf", "detergent", "washing powder"},
	{"shampoo", "shampu"},
	{"toothpaste", "paste", "manjan"},
	{"brush", "toothbrush"},
	{"tel", "hair oil"},
	{"dawai", "dawa", "medicine", "medicines", "tablet"},
	{"diaper", "diapers", "nappy"},
	{"agarbatti", "incense", "dhoop"},
	{"mombatti", "candle", "candles"},
	{"jhadu", "broom"},
	{"pocha", "mop"},
	{"balti", "bucket"},
	{"bartan", "utensils", "vessels"},
	{"kadhai", "kadai", "wok"},
	{"tawa", "tava", "griddle"},
	{"cooker", "pressure cooker"},
	{"gas", "cylinder", "lpg"},
	// electronics
	{"mobile", "phone", "fone", "smartphone", "cell"},
	{"charger", "charjer", "adapter", "adaptor"},
	{"cable", "wire", "taar", "data cable"},
	{"earphone", "earphones", "earbuds", "headphone", "headphones", "headset"},
	{"speaker", "speakers"},
	{"laptop", "computer", "pc"},
	{"tv", "television"},
	{"fridge", "refrigerator"},
	{"ac", "air conditioner"},
	{"pankha", "fan"},
	{"cooler", "air cooler"},
	{"heater", "room heater"},
	{"geyser", "geezer", "water heater"},
	{"bulb", "led bulb", "light"},
	{"battery", "cell", "batteries"},
	{"inverter", "ups"},
	{"washing machine", "washer"},
	{"mixer", "grinder", "mixie"},
	{"iron", "istri", "press"},
	{"camera", "kaimra"},
	{"power bank", "powerbank"},
	// fashion & stationery
	{"kapde", "kapda", "clothes", "clothing", "dress"},
	{"kameez", "shirt"},
	{"pant", "pants", "trouser", "trousers"},
	{"jeans", "denim"},
	{"kurta", "kurti"},
	{"saree", "sari"},
	{"juta", "jute", "shoe", "shoes", "footwear"},
	{"chappal", "slipper", "slippers", "sandal", "sandals"},
	{"ghadi", "watch"},
	{"chashma", "glasses", "spectacles", "sunglasses"},
	{"bag", "bagpack", "backpack", "jhola"},
	{"pen", "kalam"},
	{"copy", "notebook", "register"},
	{"kitab", "book", "books"},
	// vehicles & rent
	{"cycle", "bicycle", "saikal"},
	{"bike", "motorcycle", "scooter", "scooty", "two wheeler"},
	{"gaadi", "gadi", "car", "cab", "taxi"},
	{"helmet", "halmet"},
	{"seedhi", "ladder"},
	{"drill", "drill machine"},
	{"tent", "tambu"},
	{"kursi", "chair", "chairs"},
	{"mez", "table"},
	{"bistar", "mattress", "gadda"},
	{"projector", "projecter"},
	{"camera lens", "lens"},
	// services (marketplace)
	{"plumber", "plumbar", "nal wala", "nalwala"},
	{"electrician", "bijli wala", "bijliwala", "electric"},
	{"carpenter", "badhai", "furniture repair"},
	{"painter", "painting", "rang wala"},
	{"mistri", "mason", "contractor"},
	{"mechanic", "mechanik", "repair"},
	{"maid", "kaam wali", "kaamwali", "bai", "house help"},
	{"cook", "rasoiya", "khana banane wali"},
	{"driver", "chauffeur"},
	{"tutor", "tuition", "teacher", "coaching"},
	{"tailor", "darzi"},
	{"barber", "salon", "nai", "haircut"},
	{"beautician", "parlour", "parlor", "makeup"},
	{"cleaning", "safai", "deep clean"},
	{"laundry", "dhobi", "ironing"},
	{"pest control", "keede", "cockroach"},
	{"photographer", "photography", "photo shoot"},
	{"packers", "movers", "shifting"},
	{"yoga", "fitness", "trainer", "gym"},
	{"doctor", "physio", "nurse"},
	// food (home food / restaurants)
	{"khana", "khaana", "food", "meal", "meals"},
	{"nashta", "breakfast"},
	{"tiffin", "lunch box", "dabba"},
	{"biryani", "biriyani"},
	{"sabzi roti", "thali"},
	{"paratha", "parantha"},
	{"samosa", "samose"},
	{"chole bhature", "chhole bhature"},
	{"momos", "momo", "dumplings"},
	{"pizza", "pijja"},
	{"burger", "bargar"},
	{"cake", "pastry", "bakery"},
	{"mithai", "dessert", "sweet dish"},
}

// synonymIndex maps a normalised word (or phrase) to its concept group id.
var synonymIndex = func() map[string]int {
	idx := map[string]int{}
	for gi, g := range synonymGroups {
		for _, w := range g {
			idx[normPhrase(w)] = gi
		}
	}
	return idx
}()

// normPhrase normalises each word of a phrase ("Shimla Mirch" → "shimla mirch").
func normPhrase(s string) string {
	return strings.Join(normWords(searchTerms(s)), " ")
}

// expandTerms returns, for every query word (already normalised), the set of words that should match
// it: the word itself plus every word of its synonym group. Two-word phrases in the query ("cold drink",
// "shimla mirch") are also looked up as a pair. The result keeps the query's word order.
func expandTerms(norm []string) [][]string {
	out := make([][]string, 0, len(norm))
	used := make([]bool, len(norm))
	for i := 0; i < len(norm); i++ {
		if used[i] {
			continue
		}
		// a two-word concept first ("patta gobi", "cold drink")
		if i+1 < len(norm) {
			if gi, ok := synonymIndex[norm[i]+" "+norm[i+1]]; ok {
				out = append(out, groupWords(gi, norm[i]+" "+norm[i+1]))
				used[i], used[i+1] = true, true
				continue
			}
		}
		if gi, ok := synonymIndex[norm[i]]; ok {
			out = append(out, groupWords(gi, norm[i]))
		} else {
			out = append(out, []string{norm[i]})
		}
		used[i] = true
	}
	return out
}

func groupWords(gi int, first string) []string {
	seen := map[string]bool{first: true}
	words := []string{first}
	for _, w := range synonymGroups[gi] {
		n := normPhrase(w)
		if !seen[n] {
			seen[n] = true
			words = append(words, n)
		}
	}
	return words
}

// tsQueryFor builds a prefix tsquery over normalised words, with synonyms OR-ed per concept:
// "dudh amul" → "(dudh:* | milk:*) & amul:*". Multi-word synonyms become phrase-free AND groups.
func tsQueryFor(groups [][]string) string {
	parts := make([]string, 0, len(groups))
	for _, g := range groups {
		alts := make([]string, 0, len(g))
		for _, w := range g {
			ws := strings.Fields(w)
			for i := range ws {
				ws[i] = ws[i] + ":*"
			}
			if len(ws) == 1 {
				alts = append(alts, ws[0])
			} else {
				alts = append(alts, "("+strings.Join(ws, " & ")+")")
			}
		}
		if len(alts) == 1 {
			parts = append(parts, alts[0])
		} else {
			parts = append(parts, "("+strings.Join(alts, " | ")+")")
		}
	}
	return strings.Join(parts, " & ")
}

// synonymWords lists every vocabulary word, for "Did you mean" suggestions when nothing matched.
var synonymWords = func() []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range synonymGroups {
		for _, w := range g {
			n := normPhrase(w)
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	sort.Strings(out)
	return out
}()
