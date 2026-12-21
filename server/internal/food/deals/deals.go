// Package deals holds the rules of Deals that need no database (docs/designs/food-deals.md):
// how long a dish keeps, how the hidden price clock works, and who is picked to see a deal.
// Everything here is a pure function, so the rules can be tested exactly.
package deals

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// How long food keeps after it is ready, in minutes, by kind. NoDeal food is never resold.
const (
	NoDeal      = 0
	KeepCrisp   = 40  // fried and crisp food, pizza, burgers, dosa, noodles, momos
	KeepDefault = 60  // roti, sabzi, dal, thali, rice and curry, and anything not recognised
	KeepRice    = 75  // biryani and pulao
	KeepDry     = 180 // sweets, bakery and dry snacks
	MaxKeep     = 600
)

// The first matching group wins, so the shortest-keeping kinds come first: a "chocolate shake" is a shake.
var keepGroups = []struct {
	minutes int
	words   []string
}{
	{NoDeal, []string{"ice cream", "icecream", "kulfi", "shake", "smoothie", "juice", "lassi", "cold drink", "cold coffee", "soda", "mojito",
		"falooda", "chaat", "golgappa", "gol gappa", "pani puri", "panipuri", "bhel", "dahi puri", "dahi bhalla", "raita", "salad", "fruit", "sundae"}},
	{KeepCrisp, []string{"fried", "fry", "fries", "pakora", "pakoda", "samosa", "kachori", "tikki", "cutlet", "pizza", "burger", "sandwich",
		"dosa", "uttapam", "vada", "noodle", "chowmein", "chow mein", "momo", "spring roll", "roll", "wrap", "manchurian", "pasta", "maggi",
		"bhatura", "bhature", "puri", "poori", "paratha", "naan", "tikka", "kebab", "kabab", "tandoori", "omelette", "egg"}},
	{KeepRice, []string{"biryani", "biriyani", "pulao", "pulav", "fried rice"}},
	{KeepDry, []string{"sweet", "mithai", "laddu", "ladoo", "barfi", "burfi", "gulab jamun", "rasgulla", "jalebi", "halwa", "cake", "pastry",
		"cookie", "biscuit", "bread", "bun", "rusk", "namkeen", "mathri", "chips", "brownie", "muffin", "peda"}},
}

// KeepMinutes guesses how long a dish keeps from its own name and its menu category. A dish name says more
// than a category ("Paneer Tikka" in "Starters"), so the name is tried first.
func KeepMinutes(dish, category string) int {
	for _, text := range []string{dish, category} {
		text = " " + strings.ToLower(text) + " "
		for _, g := range keepGroups {
			for _, w := range g.words {
				if strings.Contains(text, w) {
					// "fried rice" keeps like rice although "fried" alone is crisp food
					if g.minutes == KeepCrisp && strings.Contains(text, "fried rice") {
						return KeepRice
					}
					return g.minutes
				}
			}
		}
	}
	return KeepDefault
}

// BagKeepMinutes is how long a whole bag keeps: as long as its shortest dish. NoDeal if any dish cannot be
// resold or the bag is empty.
func BagKeepMinutes(dishes []int) int {
	if len(dishes) == 0 {
		return NoDeal
	}
	shortest := MaxKeep
	for _, m := range dishes {
		if m <= NoDeal {
			return NoDeal
		}
		shortest = min(shortest, m)
	}
	return shortest
}

// The hidden price clock: the discount by how much of the keeping time has passed. Basis points of the
// menu price. Customers never see the clock, only the price it gives.
var discountSteps = [4]int{3000, 4000, 5000, 6000}

// DiscountBps is the discount at `now` for food that is good from readyAt until freshUntil. Before the food is
// ready the first step applies; at or after freshUntil the food is not sold, and ok is false.
func DiscountBps(readyAt, freshUntil, now time.Time) (bps int, ok bool) {
	life := freshUntil.Sub(readyAt)
	if life <= 0 || !now.Before(freshUntil) {
		return 0, false
	}
	passed := max(now.Sub(readyAt), 0)
	step := int(passed * time.Duration(len(discountSteps)) / life)
	return discountSteps[min(step, len(discountSteps)-1)], true
}

const rupee = 100

// UnitPrice is a dish's deal price: the menu price less the discount, rounded to a whole rupee and never
// below ₹1 or above the menu price.
func UnitPrice(menuPaise int64, discountBps int) int64 {
	p := menuPaise * int64(10_000-discountBps) / 10_000
	p = (p + rupee/2) / rupee * rupee
	return min(max(p, rupee), menuPaise)
}

// MinutesToDoor estimates how long after buying the food reaches the customer: the restaurant's answer and
// the rider's way to the restaurant (handoverMin), then the ride at the settings speed.
func MinutesToDoor(distanceM, speedKmph, handoverMin int) int {
	if speedKmph <= 0 {
		speedKmph = 20
	}
	return handoverMin + int(math.Ceil(float64(distanceM)*60/(float64(speedKmph)*1000)))
}

// ArrivesFresh reports whether food bought at `now` is still good at the door, with spareMin to spare.
func ArrivesFresh(freshUntil, now time.Time, minutesToDoor, spareMin int) bool {
	return !now.Add(time.Duration(minutesToDoor+spareMin) * time.Minute).After(freshUntil)
}

// Picked decides by chance whether `key` is among the pct percent chosen for a deal. The answer depends only
// on the deal's secret seed and the key, so asking again never changes it and nobody can predict it.
func Picked(seed int64, kind, key string, pct int) bool {
	if pct >= 100 {
		return true
	}
	if pct <= 0 {
		return false
	}
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], uint64(seed))
	h := sha256.New()
	h.Write(b[:])
	h.Write([]byte{0})
	h.Write([]byte(kind))
	h.Write([]byte{0})
	h.Write([]byte(key))
	sum := h.Sum(nil)
	return binary.BigEndian.Uint32(sum[:4])%100 < uint32(pct)
}

// cellDeg is the size of an area cell in degrees: about 550 m north–south.
const cellDeg = 0.005

// Cell names the small area a point lies in. Deals are offered in some cells and not in others.
func Cell(lat, lng float64) string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(int64(math.Floor(lat/cellDeg))))
	binary.BigEndian.PutUint64(b[8:], uint64(int64(math.Floor(lng/cellDeg))))
	return string(b[:])
}
