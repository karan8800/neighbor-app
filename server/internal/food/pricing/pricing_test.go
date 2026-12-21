package pricing

import (
	"errors"
	"testing"
)

// specLines is the cart of docs/designs/food-delivery-v1.md §7.1: Masala Popcorn × 1 and Gulab Jamun × 2.
func specLines() []Line {
	return []Line{
		{UnitPaise: 9900, Qty: 1, GSTBps: 500, CommissionBps: 1700},
		{UnitPaise: 4500, Qty: 2, GSTBps: 500, CommissionBps: 1700},
	}
}

func TestDeliveryFeeBoundaries(t *testing.T) {
	s := Defaults()
	for _, c := range []struct {
		m    int
		want int64
	}{
		{0, 3000}, {3000, 3000}, {3001, 3800}, {4000, 3800}, {4001, 4600}, {4200, 4600}, {5000, 4600},
	} {
		got, err := DeliveryFee(c.m, s)
		if err != nil || got != c.want {
			t.Fatalf("%d m: got %d, %v; want %d", c.m, got, err, c.want)
		}
	}
	if _, err := DeliveryFee(5001, s); !errors.Is(err, ErrTooFar) {
		t.Fatalf("5001 m: %v", err)
	}
	if _, err := DeliveryFee(-1, s); err == nil {
		t.Fatal("negative distance accepted")
	}
}

func TestQuoteMatchesSpecExample(t *testing.T) {
	b, err := Quote(specLines(), 2100, 0, Defaults())
	want := Bill{ItemTotal: 18900, DeliveryFee: 3000, FoodTax: 945, PlatformFee: 1100, PlatformGST: 198, ToPay: 24143}
	if err != nil || b != want {
		t.Fatalf("got %+v, %v; want %+v", b, err, want)
	}
}

func TestQuoteAddsTip(t *testing.T) {
	b, err := Quote(specLines(), 4200, 2000, Defaults())
	if err != nil || b.Tip != 2000 || b.DeliveryFee != 4600 || b.ToPay != 18900+4600+945+1100+198+2000 {
		t.Fatalf("got %+v, %v", b, err)
	}
}

func TestSettleMatchesSpecExample(t *testing.T) {
	lines := specLines()
	b, _ := Quote(lines, 2100, 0, Defaults())
	s := Settle(b, lines, false, 483, Defaults())
	want := Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 3000, Tax: 1721, Gateway: 483, Platform: 3830}
	if s != want {
		t.Fatalf("got %+v; want %+v", s, want)
	}
	r := Settle(b, lines, true, 483, Defaults())
	if r.Creator != 756 || r.Platform != 3074 || r.Restaurant != 15109 || r.Rider != 3000 {
		t.Fatalf("reel order: %+v", r)
	}
}

func TestSettlePaysTipToRider(t *testing.T) {
	lines := specLines()
	b, _ := Quote(lines, 2100, 2000, Defaults())
	if s := Settle(b, lines, false, 0, Defaults()); s.Rider != 5000 {
		t.Fatalf("rider should get fee + tip: %+v", s)
	}
}

// Rounding must never lose or invent a paisa, and no party other than the platform may go negative.
func TestSettleAlwaysSumsToPaid(t *testing.T) {
	d := Defaults()
	for unit := int64(100); unit < 40000; unit += 337 {
		for _, bps := range []int{0, 800, 1000, 1700} {
			lines := []Line{{unit, 3, 500, bps}, {unit + 13, 1, 1200, bps}}
			b, err := Quote(lines, 4200, 2000, d)
			if err != nil {
				t.Fatal(err)
			}
			s := Settle(b, lines, true, b.ToPay*2/100, d)
			if sum := s.Restaurant + s.Rider + s.Tax + s.Creator + s.Gateway + s.Platform; sum != b.ToPay {
				t.Fatalf("unit %d bps %d: parts %d != paid %d", unit, bps, sum, b.ToPay)
			}
			if s.Restaurant < 0 || s.Rider < 0 || s.Tax < 0 || s.Creator < 0 || s.Creator > s.Commission {
				t.Fatalf("unit %d bps %d: bad split %+v", unit, bps, s)
			}
			if want := b.ItemTotal - s.Commission - s.CommissionGST; s.Restaurant != want {
				t.Fatalf("restaurant %d, want %d", s.Restaurant, want)
			}
		}
	}
}

func TestQuoteRejectsBadInput(t *testing.T) {
	s := Defaults()
	ok := Line{9900, 1, 500, 1700}
	many := make([]Line, MaxLines+1)
	for i := range many {
		many[i] = ok
	}
	for name, c := range map[string]struct {
		l    []Line
		tip  int64
		want error
	}{
		"empty":      {nil, 0, ErrEmpty},
		"too many":   {many, 0, ErrBadLine},
		"zero qty":   {[]Line{{9900, 0, 500, 1700}}, 0, ErrBadLine},
		"neg qty":    {[]Line{{9900, -2, 500, 1700}}, 0, ErrBadLine},
		"huge qty":   {[]Line{{9900, 51, 500, 1700}}, 0, ErrBadLine},
		"free item":  {[]Line{{0, 1, 500, 1700}}, 0, ErrBadLine},
		"huge price": {[]Line{{MaxUnitPaise + 1, 1, 500, 1700}}, 0, ErrBadLine},
		"over cap":   {[]Line{{9900, 1, 500, 1701}}, 0, ErrBadLine},
		"neg rate":   {[]Line{{9900, 1, 500, -1}}, 0, ErrBadLine},
		"bad gst":    {[]Line{{9900, 1, 2801, 1700}}, 0, ErrBadLine},
		"neg tip":    {[]Line{ok}, -1, ErrBadTip},
		"huge tip":   {[]Line{ok}, MaxTipPaise + 1, ErrBadTip},
	} {
		if _, err := Quote(c.l, 1000, c.tip, s); !errors.Is(err, c.want) {
			t.Fatalf("%s: got %v, want %v", name, err, c.want)
		}
	}
	if _, err := Quote([]Line{ok}, 5001, 0, s); !errors.Is(err, ErrTooFar) {
		t.Fatalf("too far: %v", err)
	}
}

func TestHalfUp(t *testing.T) {
	for _, c := range []struct {
		x    int64
		bps  int
		want int64
	}{{33, 500, 2}, {30, 500, 2}, {29, 500, 1}, {3213, 1800, 578}, {18900, 1700, 3213}, {0, 1700, 0}} {
		if got := halfUp(c.x, int64(c.bps), 10000); got != c.want {
			t.Fatalf("halfUp(%d, %d) = %d, want %d", c.x, c.bps, got, c.want)
		}
	}
}

// The design's ₹189 order (₹241.43 paid, ₹4.83 gateway fee) with a ₹20 tip, for every way it can end.
func TestCloseEveryEnding(t *testing.T) {
	s := Defaults()
	lines := []Line{{18900, 1, 500, 1700}}
	b, err := Quote(lines, 1300, 2000, s)
	if err != nil {
		t.Fatal(err)
	}
	if b.ToPay != 26143 {
		t.Fatalf("to pay %d", b.ToPay)
	}
	const gw = 483
	for name, c := range map[string]struct {
		in   Closing
		want Split
	}{
		"delivered": {Closing{Ending: EndDelivered, RiderAssigned: true, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 5000, RiderTip: 2000, Tax: 1721, Gateway: gw, Platform: 3830}},
		"delivered after a long wait": {Closing{Ending: EndDelivered, RiderAssigned: true, WaitBonus: 1000, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 6000, RiderTip: 2000, RiderBonus: 1000, Tax: 1721, Gateway: gw, Platform: 2830}},
		"before accept": {Closing{Ending: EndRefundAll, GatewayPaise: gw},
			Split{Gateway: gw, Platform: -gw, Refund: 26143}},
		"customer cancels, no rider yet": {Closing{Ending: EndCustomerCancel, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Tax: 1721, Gateway: gw, Platform: 3830, Refund: 5000}},
		"customer cancels, rider assigned": {Closing{Ending: EndCustomerCancel, RiderAssigned: true, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 2000, Tax: 1721, Gateway: gw, Platform: 3830, Refund: 3000}},
		"restaurant cancels, no rider yet": {Closing{Ending: EndRestaurantCancel, GatewayPaise: gw},
			Split{Gateway: gw, Platform: -gw, Refund: 26143}},
		"restaurant cancels, rider assigned": {Closing{Ending: EndRestaurantCancel, RiderAssigned: true, GatewayPaise: gw},
			Split{Rider: 2000, Gateway: gw, Platform: -gw - 2000, Refund: 26143}},
		"staff cancel, rider assigned": {Closing{Ending: EndPlatformCancel, RiderAssigned: true, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 2000, Tax: 578, Gateway: gw, Platform: -15109 - 578 - gw - 2000, Refund: 26143}},
		"staff cancel, no rider yet": {Closing{Ending: EndPlatformCancel, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Tax: 578, Gateway: gw, Platform: -15109 - 578 - gw, Refund: 26143}},
		"failed after pickup": {Closing{Ending: EndFailed, RiderAssigned: true, WaitBonus: 1000, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 4000, RiderBonus: 1000, Tax: 578, Gateway: gw, Platform: -15109 - 578 - gw - 4000, Refund: 26143}},
		"failed, the rider's fault": {Closing{Ending: EndFailedRider, RiderAssigned: true, WaitBonus: 1000, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Tax: 578, Gateway: gw, Platform: -15109 - 578 - gw, Refund: 26143}},
		"no rider was found": {Closing{Ending: EndNoRider, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Tax: 578, Gateway: gw, Platform: -15109 - 578 - gw, Refund: 26143}},
		"refused at the door": {Closing{Ending: EndRefused, RiderAssigned: true, GatewayPaise: gw},
			Split{Commission: 3213, CommissionGST: 578, Restaurant: 15109, Rider: 3000, Tax: 578, Gateway: gw, Platform: -15109 - 3000 - 578 - gw, Refund: 26143}},
	} {
		got := Close(b, lines, c.in, s)
		if got != c.want {
			t.Fatalf("%s:\n got %+v\nwant %+v", name, got, c.want)
		}
		if sum := got.Restaurant + got.Rider + got.Tax + got.Creator + got.Gateway + got.Platform + got.Refund; sum != b.ToPay {
			t.Fatalf("%s: parts %d != paid %d", name, sum, b.ToPay)
		}
	}
}

// Whatever the settings, the parts sum to what was paid and nobody but the platform can go negative.
func TestCloseAlwaysBalances(t *testing.T) {
	for _, cancelPay := range []int64{0, 2000, 9000} { // 9000 is more than any delivery fee
		s := Defaults()
		s.RiderCancelPaise = cancelPay
		lines := []Line{{12345, 3, 1200, 1100}, {999, 7, 500, 0}}
		for _, dist := range []int{0, 3000, 4200, 5000} {
			for _, tip := range []int64{0, 1500} {
				b, err := Quote(lines, dist, tip, s)
				if err != nil {
					t.Fatal(err)
				}
				for e := EndDelivered; e <= EndFailedRider+1; e++ {
					for _, assigned := range []bool{false, true} {
						sp := Close(b, lines, Closing{Ending: e, RiderAssigned: assigned, WaitBonus: 1000, FromReel: true, GatewayPaise: b.ToPay * 2 / 100}, s)
						if sum := sp.Restaurant + sp.Rider + sp.Tax + sp.Creator + sp.Gateway + sp.Platform + sp.Refund; sum != b.ToPay {
							t.Fatalf("ending %d: parts %d != paid %d", e, sum, b.ToPay)
						}
						if sp.Restaurant < 0 || sp.Rider < 0 || sp.Tax < 0 || sp.Creator < 0 || sp.Refund < 0 || sp.Refund > b.ToPay {
							t.Fatalf("ending %d: bad split %+v", e, sp)
						}
						if e != EndDelivered && sp.Creator != 0 {
							t.Fatalf("ending %d pays a creator: %+v", e, sp)
						}
					}
				}
			}
		}
	}
}

// A dish taken off the bill gives back exactly the dish and its tax, and what is left is the bill the
// remaining cart would have had.
func TestRemoveLines(t *testing.T) {
	s := Defaults()
	keep := Line{UnitPaise: 12000, Qty: 1, GSTBps: 500, CommissionBps: 1700}
	gone := Line{UnitPaise: 3333, Qty: 3, GSTBps: 500, CommissionBps: 1500}
	both, err := Quote([]Line{keep, gone}, 2000, 2000, s)
	if err != nil {
		t.Fatal(err)
	}
	alone, err := Quote([]Line{keep}, 2000, 2000, s)
	if err != nil {
		t.Fatal(err)
	}
	smaller, refund := Remove(both, []Line{gone})
	if smaller != alone {
		t.Fatalf("after removal: %+v, want %+v", smaller, alone)
	}
	if refund != 9999+500 || smaller.ToPay+refund != both.ToPay {
		t.Fatalf("refund %d, bills %d → %d", refund, both.ToPay, smaller.ToPay)
	}
	// What is left still splits to the paisa.
	sp := Close(smaller, []Line{keep}, Closing{Ending: EndDelivered, GatewayPaise: 300}, s)
	if got := sp.Restaurant + sp.Rider + sp.Tax + sp.Creator + sp.Gateway + sp.Platform + sp.Refund; got != smaller.ToPay {
		t.Fatalf("split sums to %d, want %d", got, smaller.ToPay)
	}
}

// A resold bag (a cancelled order's food bought as a deal): the restaurant was paid by the first order, so it
// gets nothing here, no commission is charged, and the books still balance for every ending.
func TestCloseResale(t *testing.T) {
	s := Defaults()
	lines := []Line{{10100, 1, 500, 0}} // the ₹144 dish at ₹101
	b, err := Quote(lines, 1300, 0, s)
	if err != nil {
		t.Fatal(err)
	}
	const gw = 300
	got := Close(b, lines, Closing{Ending: EndDelivered, RiderAssigned: true, GatewayPaise: gw, Resale: true}, s)
	want := Split{Rider: 3000, Tax: 505 + 198, Gateway: gw}
	want.Platform = b.ToPay - want.Rider - want.Tax - gw
	if got != want {
		t.Fatalf("delivered:\n got %+v\nwant %+v", got, want)
	}
	if want.Platform != 10100+1100-gw {
		t.Fatalf("platform keeps the food money and its fee less the gateway fee, got %d", want.Platform)
	}
	withCommission := []Line{{10100, 2, 500, 1700}}
	b2, _ := Quote(withCommission, 4200, 1500, s)
	for e := EndDelivered; e <= EndFailedRider+1; e++ {
		for _, assigned := range []bool{false, true} {
			sp := Close(b2, withCommission, Closing{Ending: e, RiderAssigned: assigned, FromReel: true, GatewayPaise: gw, Resale: true}, s)
			if sp.Restaurant != 0 || sp.Commission != 0 || sp.CommissionGST != 0 || sp.Creator != 0 {
				t.Fatalf("ending %d pays the restaurant again: %+v", e, sp)
			}
			if sum := sp.Rider + sp.Tax + sp.Gateway + sp.Platform + sp.Refund; sum != b2.ToPay || sp.Tax < 0 {
				t.Fatalf("ending %d: parts %d != paid %d (%+v)", e, sum, b2.ToPay, sp)
			}
		}
	}
}
