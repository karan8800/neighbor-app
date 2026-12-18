// Package pricing holds the money rules of NeighborDoor Food (docs/designs/food-delivery-v1.md §7).
//
// It is pure: no database, no clock, no I/O. Every amount is an int64 number of paise and every rate is
// in basis points (1 bps = 0.01%). Computed amounts are rounded half up to the paisa, and the platform's
// share is always the remainder, so the parties of an order sum exactly to what the customer paid.
package pricing

import "errors"

// Input limits. They keep every intermediate product far inside int64 and reject nonsense carts.
const (
	MaxLines     = 50
	MaxQty       = 50
	MinUnitPaise = 100       // ₹1
	MaxUnitPaise = 5_000_000 // ₹50,000
	MaxTipPaise  = 100_000   // ₹1,000
	MaxGSTBps    = 2800
	bpsBase      = 10_000
)

var (
	ErrEmpty   = errors.New("pricing: no lines")
	ErrBadLine = errors.New("pricing: invalid line")
	ErrBadTip  = errors.New("pricing: invalid tip")
	ErrTooFar  = errors.New("pricing: beyond the delivery distance")
)

// Settings are the owner-editable values of food_settings. A snapshot is stored with every order.
type Settings struct {
	PlatformFeePaise  int64 // what the customer pays NeighborDoor per order, before GST
	PlatformGSTBps    int   // GST charged on the platform fee
	BaseDeliveryPaise int64 // delivery fee up to BaseDistanceM
	BaseDistanceM     int
	PerKmPaise        int64 // added for every started km beyond BaseDistanceM
	MaxDistanceM      int   // orders beyond this are refused
	CommissionCapBps  int   // no restaurant or item rate may exceed this
	CommissionGSTBps  int   // GST the restaurant pays on the commission
	ReelShareNum      int   // the creator's share of the commission is Num/Den
	ReelShareDen      int
}

// Defaults are the values the owner fixed on 2026-12-18.
func Defaults() Settings {
	return Settings{
		PlatformFeePaise:  1100,
		PlatformGSTBps:    1800,
		BaseDeliveryPaise: 3000,
		BaseDistanceM:     3000,
		PerKmPaise:        800,
		MaxDistanceM:      5000,
		CommissionCapBps:  1700,
		CommissionGSTBps:  1800,
		ReelShareNum:      4,
		ReelShareDen:      17,
	}
}

// Line is one cart line with its rates already resolved (item override or the restaurant's rate).
type Line struct {
	UnitPaise     int64
	Qty           int
	GSTBps        int
	CommissionBps int
}

func (l Line) total() int64 { return l.UnitPaise * int64(l.Qty) }

// Bill is what the customer sees and pays. ToPay is the sum of the other fields.
type Bill struct {
	ItemTotal   int64
	DeliveryFee int64
	FoodTax     int64
	PlatformFee int64
	PlatformGST int64
	Tip         int64
	ToPay       int64
}

// Split is where a paid Bill goes. Restaurant + Rider + Tax + Creator + Gateway + Platform == Bill.ToPay.
// Commission and CommissionGST are shown on the restaurant's statement; they are already inside the
// Restaurant, Tax, Creator and Platform amounts.
type Split struct {
	Commission    int64
	CommissionGST int64
	Restaurant    int64
	Rider         int64
	Tax           int64
	Creator       int64
	Gateway       int64
	Platform      int64
}

// halfUp returns x*num/den rounded half up. x, num and den must not be negative and den must be positive.
func halfUp(x, num, den int64) int64 { return (x*num + den/2) / den }

// DeliveryFee is the fee for a road distance in metres: the base fee up to BaseDistanceM, then PerKmPaise
// for every started kilometre beyond it. Distances beyond MaxDistanceM return ErrTooFar.
func DeliveryFee(distanceM int, s Settings) (int64, error) {
	if distanceM < 0 {
		return 0, ErrBadLine
	}
	if distanceM > s.MaxDistanceM {
		return 0, ErrTooFar
	}
	if distanceM <= s.BaseDistanceM {
		return s.BaseDeliveryPaise, nil
	}
	extraKm := int64(distanceM-s.BaseDistanceM+999) / 1000
	return s.BaseDeliveryPaise + extraKm*s.PerKmPaise, nil
}

func validate(lines []Line, s Settings) error {
	if len(lines) == 0 {
		return ErrEmpty
	}
	if len(lines) > MaxLines {
		return ErrBadLine
	}
	for _, l := range lines {
		if l.Qty < 1 || l.Qty > MaxQty || l.UnitPaise < MinUnitPaise || l.UnitPaise > MaxUnitPaise ||
			l.GSTBps < 0 || l.GSTBps > MaxGSTBps || l.CommissionBps < 0 || l.CommissionBps > s.CommissionCapBps {
			return ErrBadLine
		}
	}
	return nil
}

// Quote prices a cart for a delivery distance and an optional tip.
func Quote(lines []Line, distanceM int, tipPaise int64, s Settings) (Bill, error) {
	if err := validate(lines, s); err != nil {
		return Bill{}, err
	}
	if tipPaise < 0 || tipPaise > MaxTipPaise {
		return Bill{}, ErrBadTip
	}
	fee, err := DeliveryFee(distanceM, s)
	if err != nil {
		return Bill{}, err
	}
	b := Bill{DeliveryFee: fee, PlatformFee: s.PlatformFeePaise, Tip: tipPaise}
	for _, l := range lines {
		b.ItemTotal += l.total()
		b.FoodTax += halfUp(l.total(), int64(l.GSTBps), bpsBase)
	}
	b.PlatformGST = halfUp(b.PlatformFee, int64(s.PlatformGSTBps), bpsBase)
	b.ToPay = b.ItemTotal + b.DeliveryFee + b.FoodTax + b.PlatformFee + b.PlatformGST + b.Tip
	return b, nil
}

// Settle splits a bill produced by Quote for the same lines. gatewayPaise is the payment gateway's actual
// charge (fee plus its tax). The platform keeps the remainder, which can be negative when the gateway
// charge exceeds the commission and platform fee.
func Settle(b Bill, lines []Line, fromReel bool, gatewayPaise int64, s Settings) Split {
	var sp Split
	for _, l := range lines {
		sp.Commission += halfUp(l.total(), int64(l.CommissionBps), bpsBase)
	}
	sp.CommissionGST = halfUp(sp.Commission, int64(s.CommissionGSTBps), bpsBase)
	if fromReel && s.ReelShareDen > 0 {
		sp.Creator = halfUp(sp.Commission, int64(s.ReelShareNum), int64(s.ReelShareDen))
	}
	sp.Restaurant = b.ItemTotal - sp.Commission - sp.CommissionGST
	sp.Rider = b.DeliveryFee + b.Tip
	sp.Tax = b.FoodTax + b.PlatformGST + sp.CommissionGST
	sp.Gateway = gatewayPaise
	sp.Platform = b.ToPay - sp.Restaurant - sp.Rider - sp.Tax - sp.Creator - sp.Gateway
	return sp
}
