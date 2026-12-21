package deals

import (
	"testing"
	"time"
)

func TestKeepMinutes(t *testing.T) {
	for _, c := range []struct {
		dish, category string
		want           int
	}{
		{"Mango Ice Cream", "Desserts", NoDeal},
		{"Chocolate Shake", "Drinks", NoDeal},
		{"Aloo Tikki Chaat", "Snacks", NoDeal},
		{"Green Salad", "Sides", NoDeal},
		{"Paneer Tikka", "Starters", KeepCrisp},
		{"Masala Dosa", "South Indian", KeepCrisp},
		{"Veg Momos", "Chinese", KeepCrisp},
		{"Margherita Pizza", "Pizza", KeepCrisp},
		{"Dal Makhani", "Main course", KeepDefault},
		{"Rajma Chawal", "Meals", KeepDefault},
		{"Special Thali", "Thali", KeepDefault},
		{"Chicken Biryani", "Rice", KeepRice},
		{"Veg Fried Rice", "Chinese", KeepRice},
		{"Gulab Jamun", "Desserts", KeepDry},
		{"Chocolate Cake", "Bakery", KeepDry},
		{"Chef's Special", "Sweets", KeepDry},
		{"Chef's Special", "Today", KeepDefault},
	} {
		if got := KeepMinutes(c.dish, c.category); got != c.want {
			t.Errorf("KeepMinutes(%q, %q) = %d, want %d", c.dish, c.category, got, c.want)
		}
	}
}

func TestBagKeepMinutes(t *testing.T) {
	for _, c := range []struct {
		in   []int
		want int
	}{
		{nil, NoDeal},
		{[]int{60}, 60},
		{[]int{75, 40, 180}, 40},
		{[]int{60, NoDeal}, NoDeal},
		{[]int{9999}, MaxKeep},
	} {
		if got := BagKeepMinutes(c.in); got != c.want {
			t.Errorf("BagKeepMinutes(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}

func TestDiscountGrowsWithTimeAndStops(t *testing.T) {
	ready := time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)
	until := ready.Add(60 * time.Minute)
	for _, c := range []struct {
		afterMin int
		want     int
		ok       bool
	}{
		{-10, 3000, true}, // still cooking: the first step
		{0, 3000, true},
		{14, 3000, true},
		{15, 4000, true},
		{29, 4000, true},
		{30, 5000, true},
		{45, 6000, true},
		{59, 6000, true},
		{60, 0, false},
		{90, 0, false},
	} {
		got, ok := DiscountBps(ready, until, ready.Add(time.Duration(c.afterMin)*time.Minute))
		if got != c.want || ok != c.ok {
			t.Errorf("after %d min: %d %v, want %d %v", c.afterMin, got, ok, c.want, c.ok)
		}
	}
	if _, ok := DiscountBps(ready, ready, ready); ok {
		t.Error("food with no keeping time must not be sold")
	}
}

func TestUnitPrice(t *testing.T) {
	for _, c := range []struct {
		menu int64
		bps  int
		want int64
	}{
		{14400, 3000, 10100}, // ₹144 less 30% = ₹100.80 → ₹101
		{14400, 6000, 5800},  // ₹57.60 → ₹58
		{100, 6000, 100},     // never below ₹1
		{150, 3000, 100},     // ₹1.05 → ₹1
		{150, 0, 150},        // never above the menu price
	} {
		if got := UnitPrice(c.menu, c.bps); got != c.want {
			t.Errorf("UnitPrice(%d, %d) = %d, want %d", c.menu, c.bps, got, c.want)
		}
	}
}

func TestArrivesFresh(t *testing.T) {
	now := time.Date(2027, 1, 5, 20, 0, 0, 0, time.UTC)
	until := now.Add(30 * time.Minute)
	if got := MinutesToDoor(3000, 20, 8); got != 17 {
		t.Fatalf("MinutesToDoor = %d, want 17", got)
	}
	if !ArrivesFresh(until, now, 25, 5) {
		t.Error("25 min to the door + 5 spare fits in 30")
	}
	if ArrivesFresh(until, now, 26, 5) {
		t.Error("26 min to the door + 5 spare does not fit in 30")
	}
}

func TestPickedIsStableAndRoughlyFair(t *testing.T) {
	if !Picked(1, "user", "a", 100) || Picked(1, "user", "a", 0) {
		t.Fatal("100% picks everyone and 0% nobody")
	}
	in := 0
	for i := 0; i < 5000; i++ {
		key := string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		got := Picked(42, "user", key, 20)
		if got != Picked(42, "user", key, 20) {
			t.Fatal("asking again changed the answer")
		}
		if got {
			in++
		}
	}
	if in < 850 || in > 1150 {
		t.Errorf("20%% picked %d of 5000", in)
	}
	// another deal picks another set of people
	same := 0
	for i := 0; i < 200; i++ {
		key := string(rune('a' + i))
		if Picked(1, "user", key, 50) == Picked(2, "user", key, 50) {
			same++
		}
	}
	if same == 200 {
		t.Error("two deals picked exactly the same people")
	}
}

func TestCell(t *testing.T) {
	if Cell(28.6280, 77.3661) != Cell(28.6281, 77.3663) {
		t.Error("two points a few metres apart are in one cell")
	}
	if Cell(28.6280, 77.3649) == Cell(28.6380, 77.3649) {
		t.Error("points 1 km apart are in different cells")
	}
	if Cell(-0.001, 0.001) == Cell(0.001, 0.001) {
		t.Error("cells must not fold around zero")
	}
}
