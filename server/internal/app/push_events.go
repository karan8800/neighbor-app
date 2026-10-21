package app

import "fmt"

// Notifications for deal events that don't already arrive as a chat message.

// stageLabels match the cooking steps on the website and in the app.
var stageLabels = map[string]string{
	"accepted": "Order confirmed", "shopping": "Getting ingredients", "cooking": "Cooking",
	"packing": "Packing", "ready": "Ready for pickup", "onway": "On the way", "delivered": "Delivered",
}

// offerPush: someone answered your bike, food or rent request.
func offerPush(p *postRow, from *user, price, eta int) pushNote {
	name := pushName(from)
	n := pushNote{Kind: "deal", Tag: "offer-" + p.PublicID,
		Data: map[string]string{"type": "chat", "post": p.PublicID, "with": from.PublicID}}
	switch p.Kind {
	case "food":
		n.Title = "🍲 New offer: " + p.Title
		n.Body = fmt.Sprintf("%s can cook it for %s, ready in %s.", name, rupees(price), etaText(eta))
	case "bike":
		n.Title = "🛵 " + name + " can give you a ride"
		n.Body = fmt.Sprintf("For “%s”. Open it to chat or choose.", p.Title)
	default:
		n.Title = "🔧 " + name + " can lend it to you"
		n.Body = fmt.Sprintf("For “%s”. Open it to chat or choose.", p.Title)
	}
	return n
}

func etaText(m int) string {
	if m >= 60 && m%60 == 0 {
		if m == 60 {
			return "1 hour"
		}
		return fmt.Sprintf("%d hours", m/60)
	}
	if m > 60 {
		return fmt.Sprintf("%d h %d min", m/60, m%60)
	}
	return fmt.Sprintf("%d min", m)
}
