package app

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// NeighborDoor shop codes. Every shop has a type code (the kind of shop, chosen by the seller) and a number
// that is unique across all shops and never changes; together they make the code written on the board outside
// the shop and on the riders' bags, e.g. G-1001. The types follow what sells most in quick commerce, as
// neighbourhood shops. Each type has the bazaar category its products are browsed under by default.
// The clients keep the same list with friendly names (web SHOP_TYPES, mobile shopTypes): keep all three in step.
var shopTypes = map[string]string{
	"G":  "grocery",       // Grocery & Kirana
	"F":  "fruits-veg",    // Fruits
	"V":  "fruits-veg",    // Vegetables (sabzi)
	"D":  "dairy-bakery",  // Dairy: milk, paneer, curd
	"B":  "dairy-bakery",  // Bakery
	"SW": "snacks-drinks", // Sweets & mithai
	"M":  "meat-fish",     // Meat, fish & eggs
	"C":  "pharmacy",      // Chemist (medical store)
	"BT": "personal-care", // Beauty & cosmetics
	"AP": "fashion",       // Apparel (clothes)
	"FW": "fashion",       // Footwear
	"H":  "home-kitchen",  // Hardware & paint
	"HK": "home-kitchen",  // Home & kitchen: utensils, crockery
	"EL": "electronics",   // Electricals & electronics
	"MB": "mobiles",       // Mobiles & accessories
	"ST": "stationery",    // Stationery & books
	"GT": "other",         // Gifts & toys
	"PT": "pet",           // Pet supplies
	"R":  "restaurant",    // Restaurant & food
	"O":  "other",         // Other
}

// categoryShopType is the type given to a shop that only told us its category (apps before shop codes).
var categoryShopType = map[string]string{
	"grocery": "G", "fruits-veg": "V", "dairy-bakery": "D", "snacks-drinks": "G", "meat-fish": "M", "pharmacy": "C",
	"personal-care": "BT", "home-kitchen": "HK", "electronics": "EL", "mobiles": "MB", "fashion": "AP",
	"stationery": "ST", "pet": "PT", "restaurant": "R", "other": "O",
}

func shopCode(shopType string, no int64) string { return fmt.Sprintf("%s-%d", shopType, no) }

var (
	shopCodeRe   = regexp.MustCompile(`^([A-Za-z]{1,2})\s*-?\s*(\d{4,7})$`)
	shopNumberRe = regexp.MustCompile(`^\d{4,7}$`)
)

// parseShopCode reads what a customer typed as a shop code: "G-1001", "g 1001", "G1001" give the code;
// a bare "1001" gives only the number. ok is false for anything else.
func parseShopCode(q string) (code string, no int64, ok bool) {
	q = strings.TrimSpace(q)
	if m := shopCodeRe.FindStringSubmatch(q); m != nil {
		if _, known := shopTypes[strings.ToUpper(m[1])]; known {
			n, _ := strconv.ParseInt(m[2], 10, 64)
			return shopCode(strings.ToUpper(m[1]), n), n, true
		}
		return "", 0, false
	}
	if shopNumberRe.MatchString(q) {
		n, _ := strconv.ParseInt(q, 10, 64)
		return "", n, true
	}
	return "", 0, false
}
