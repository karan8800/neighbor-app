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
	RiderCancelPaise  int64 // what a rider gets when an order is cancelled after they were assigned
	WaitBonusPaise    int64 // added to the rider's pay after a long wait at the restaurant
	WaitBonusAfterMin int   // how long that wait is, in minutes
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
		RiderCancelPaise:  2000,
		WaitBonusPaise:    1000,
		WaitBonusAfterMin: 10,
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

// Split is where a paid Bill goes. Restaurant + Rider + Tax + Creator + Gateway + Platform + Refund == Bill.ToPay.
// Commission and CommissionGST are shown on the restaurant's statement, RiderTip and RiderBonus on the rider's;
// they are already inside the other amounts.
type Split struct {
	Commission    int64
	CommissionGST int64
	Restaurant    int64
	Rider         int64
	RiderTip      int64
	RiderBonus    int64
	Tax           int64
	Creator       int64
	Gateway       int64
	Platform      int64
	Refund        int64 // what goes back to the customer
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
	sp.RiderTip = b.Tip
	sp.Tax = b.FoodTax + b.PlatformGST + sp.CommissionGST
	sp.Gateway = gatewayPaise
	sp.Platform = b.ToPay - sp.Restaurant - sp.Rider - sp.Tax - sp.Creator - sp.Gateway
	return sp
}

// Ending is how an order finished, as far as money is concerned (design §7.2, §7.4).
type Ending int

const (
	// EndDelivered: the food reached the door, or the customer could not be found. Everyone is paid.
	EndDelivered Ending = iota
	// EndRefundAll: it ended before the kitchen accepted (expired, rejected, missed, cancelled). Everything
	// goes back and NeighborDoor bears the gateway fee.
	EndRefundAll
	// EndCustomerCancel: the customer cancelled after Accept. The food is paid for (commission applies); the
	// delivery fee and tip go back, less the rider's cancel pay when a rider was already assigned.
	EndCustomerCancel
	// EndRestaurantCancel: the restaurant cancelled after Accept. Everything goes back; a rider who was
	// already assigned still gets the cancel pay, from NeighborDoor.
	EndRestaurantCancel
	// EndRefused: the customer refused the bag at the door (seal broken). Everything goes back; the restaurant
	// and the rider are paid until a review finds one of them at fault. The tip is refunded.
	EndRefused
	// EndNoRider: the kitchen cooked but no rider could be found. Everything goes back to the customer and the
	// restaurant is still paid for the food, as it was promised; NeighborDoor bears it.
	EndNoRider
	// EndPlatformCancel: NeighborDoor staff ended it after Accept and before pickup, and neither the customer nor
	// the kitchen is to blame. Everything goes back, the restaurant is paid for the food, and a rider who was
	// already assigned gets the cancel pay; NeighborDoor bears it.
	EndPlatformCancel
	// EndFailed: staff ended it after pickup (an accident, spilled food). Everything goes back and the restaurant
	// is paid, and so is the rider for the ride. The tip is refunded. NeighborDoor bears it.
	EndFailed
	// EndFailedRider: as EndFailed, but the rider caused it and is not paid.
	EndFailedRider
)

// Closing is what Close needs to know beyond the bill.
type Closing struct {
	Ending        Ending
	RiderAssigned bool  // a rider held the order when it ended
	// Resale: the food was already paid for once (a cancelled order's bag sold as a deal), so the restaurant
	// earns nothing more and no commission is charged; what the buyer paid for it is NeighborDoor's.
	Resale bool
	WaitBonus     int64 // the wait bonus this rider earned, already decided (0 or Settings.WaitBonusPaise)
	FromReel      bool
	GatewayPaise  int64
}

// Close splits a paid bill for the way its order ended. The platform keeps the remainder, which is negative
// whenever NeighborDoor bears a cost, so the parties and the refund always sum exactly to what was paid.
func Close(b Bill, lines []Line, c Closing, s Settings) Split {
	full := Settle(b, lines, c.FromReel && c.Ending == EndDelivered, c.GatewayPaise, s)
	var cancelPay int64
	if c.RiderAssigned {
		cancelPay = s.RiderCancelPaise
	}
	sp := Split{Gateway: c.GatewayPaise}
	switch c.Ending {
	case EndDelivered:
		sp = full
		sp.RiderBonus = c.WaitBonus
		sp.Rider += c.WaitBonus
	case EndCustomerCancel:
		sp.Commission, sp.CommissionGST = full.Commission, full.CommissionGST
		sp.Restaurant, sp.Tax = full.Restaurant, full.Tax
		sp.Rider = cancelPay
		sp.Refund = b.DeliveryFee + b.Tip - min(cancelPay, b.DeliveryFee)
	case EndRestaurantCancel:
		sp.Rider = cancelPay
		sp.Refund = b.ToPay
	case EndRefused:
		sp.Commission, sp.CommissionGST = full.Commission, full.CommissionGST
		sp.Restaurant, sp.Tax = full.Restaurant, full.CommissionGST
		sp.RiderBonus = c.WaitBonus
		sp.Rider = b.DeliveryFee + c.WaitBonus
		sp.Refund = b.ToPay
	case EndNoRider:
		sp.Commission, sp.CommissionGST = full.Commission, full.CommissionGST
		sp.Restaurant, sp.Tax = full.Restaurant, full.CommissionGST
		sp.Refund = b.ToPay
	case EndPlatformCancel:
		sp.Commission, sp.CommissionGST = full.Commission, full.CommissionGST
		sp.Restaurant, sp.Tax = full.Restaurant, full.CommissionGST
		sp.Rider = cancelPay
		sp.Refund = b.ToPay
	case EndFailed, EndFailedRider:
		sp.Commission, sp.CommissionGST = full.Commission, full.CommissionGST
		sp.Restaurant, sp.Tax = full.Restaurant, full.CommissionGST
		if c.Ending == EndFailed {
			sp.RiderBonus = c.WaitBonus
			sp.Rider = b.DeliveryFee + c.WaitBonus
		}
		sp.Refund = b.ToPay
	default: // EndRefundAll, and anything unknown gives the money back
		sp.Refund = b.ToPay
	}
	if c.Resale {
		sp.Tax -= sp.CommissionGST
		sp.Restaurant, sp.Commission, sp.CommissionGST, sp.Creator = 0, 0, 0, 0
	}
	sp.Platform = b.ToPay - sp.Restaurant - sp.Rider - sp.Tax - sp.Creator - sp.Gateway - sp.Refund
	return sp
}

// Remove takes whole lines off a bill that Quote produced for a cart containing them: the dishes and their tax
// come off, everything else stays. It returns the smaller bill and what goes back to the customer, so
// smaller.ToPay + refund == b.ToPay. The caller keeps at least one line on the order.
func Remove(b Bill, removed []Line) (smaller Bill, refund int64) {
	smaller = b
	for _, l := range removed {
		smaller.ItemTotal -= l.total()
		smaller.FoodTax -= halfUp(l.total(), int64(l.GSTBps), bpsBase)
	}
	refund = (b.ItemTotal - smaller.ItemTotal) + (b.FoodTax - smaller.FoodTax)
	smaller.ToPay = b.ToPay - refund
	return smaller, refund
}
