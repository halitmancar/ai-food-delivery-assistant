package tools

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func confirmationFixture(t *testing.T) (*OrderConfirmations, *time.Time, []CartItem) {
	t.Helper()
	now := time.Date(2026, 8, 20, 12, 0, 0, 0, time.FixedZone("case", 3*60*60))
	userStore := &UserStore{usersByID: map[string]User{"u": {ID: "u", District: "D", Address: "A", WalletBalanceTRY: 100, PaymentMethod: true, AgeVerified: true}}}
	restaurantStore := &RestaurantStore{restaurantsByID: map[string]Restaurant{"r": {ID: "r", DeliveryDistricts: []string{"D"}, MinOrderTRY: 100, DeliveryFeeTRY: 25, Menu: []MenuItem{{ItemID: "a", PriceTRY: 100, Available: true}, {ItemID: "b", PriceTRY: 50, Available: true}}}}}
	return NewOrderConfirmations(NewCheckout(userStore, restaurantStore), func() time.Time { return now }), &now, []CartItem{{ItemID: "a", Qty: 1}, {ItemID: "b", Qty: 1}}
}

func TestOrderConfirmationBinding(t *testing.T) {
	for _, name := range []string{"fabricated", "wrong user", "wrong restaurant", "quantity", "item", "price", "wallet split", "address", "availability", "same turn", "earlier turn", "expired", "expiry boundary", "clock backwards"} {
		t.Run(name, func(t *testing.T) {
			confirmations, now, items := confirmationFixture(t)
			confirmation, eligibility, err := confirmations.Prepare("u", "r", items, 1)
			if err != nil || confirmation == nil || eligibility.Requirement != "" {
				t.Fatalf("prepare: %v", err)
			}
			token, userID, restaurantID, turn := confirmation.Token, "u", "r", uint64(2)
			switch name {
			case "fabricated":
				token = "abc123"
			case "wrong user":
				userID = "other"
			case "wrong restaurant":
				restaurantID = "other"
			case "quantity":
				items[0].Qty = 2
			case "item":
				items = []CartItem{{ItemID: "a", Qty: 1}}
			case "price":
				r := confirmations.checkout.restaurantStore.restaurantsByID["r"]
				r.Menu[0].PriceTRY++
				confirmations.checkout.restaurantStore.restaurantsByID["r"] = r
			case "wallet split":
				u := confirmations.checkout.userStore.usersByID["u"]
				u.WalletBalanceTRY++
				confirmations.checkout.userStore.usersByID["u"] = u
			case "address":
				u := confirmations.checkout.userStore.usersByID["u"]
				u.Address = "B"
				confirmations.checkout.userStore.usersByID["u"] = u
			case "availability":
				r := confirmations.checkout.restaurantStore.restaurantsByID["r"]
				r.Menu[0].Available = false
				confirmations.checkout.restaurantStore.restaurantsByID["r"] = r
			case "same turn":
				turn = 1
			case "earlier turn":
				turn = 0
			case "expired":
				*now = now.Add(6 * time.Minute)
			case "expiry boundary":
				*now = now.Add(5 * time.Minute)
			case "clock backwards":
				*now = now.Add(-time.Second)
			}
			approval, err := confirmations.Consume(token, userID, restaurantID, items, turn)
			if !errors.Is(err, ErrInvalidConfirmation) || approval.IdempotencyKey != "" {
				t.Fatalf("invalid approval: %+v %v", approval, err)
			}
		})
	}
}

func TestOrderConfirmationCopyCanonicalizationAndReplay(t *testing.T) {
	confirmations, now, items := confirmationFixture(t)
	confirmation, _, err := confirmations.Prepare("u", "r", items, 1)
	if err != nil {
		t.Fatal(err)
	}
	token := confirmation.Token
	// Neither returned display fields nor caller-owned items change the record.
	confirmation.ExpiresAt = now.Add(24 * time.Hour)
	items[0].Qty = 99
	*now = now.Add(5*time.Minute - time.Nanosecond)
	userBefore := confirmations.checkout.userStore.usersByID["u"]
	approval, err := confirmations.Consume(token, "u", "r", []CartItem{{ItemID: "b", Qty: 1}, {ItemID: "a", Qty: 1}}, 2)
	if err != nil || approval.Quote.TotalTRY != 175 || approval.WalletTRY != 100 || approval.CardTRY != 75 || approval.IdempotencyKey == "" {
		t.Fatalf("approval: %+v %v", approval, err)
	}
	if confirmations.checkout.userStore.usersByID["u"] != userBefore {
		t.Fatal("confirmation charged user")
	}
	if _, err := confirmations.Consume(token, "u", "r", approval.Items, 3); !errors.Is(err, ErrInvalidConfirmation) {
		t.Fatal("replay accepted")
	}
	split := []CartItem{{ItemID: "a", Qty: 1}, {ItemID: "a", Qty: 1}}
	fresh, _, err := confirmations.Prepare("u", "r", split, 3)
	if err != nil {
		t.Fatal(err)
	}
	second, err := confirmations.Consume(fresh.Token, "u", "r", []CartItem{{ItemID: "a", Qty: 2}}, 4)
	if err != nil || second.IdempotencyKey == approval.IdempotencyKey {
		t.Fatalf("canonical equivalent failed or key reused: %v", err)
	}
}

func TestOrderConfirmationBlockedAndFresh(t *testing.T) {
	confirmations, now, items := confirmationFixture(t)
	blocked, eligibility, err := confirmations.Prepare("u", "r", []CartItem{{ItemID: "b", Qty: 1}}, 1)
	if err != nil || blocked != nil || eligibility.Requirement != "min_order" || len(confirmations.pending) != 0 {
		t.Fatal("blocked request issued token")
	}
	old, _, err := confirmations.Prepare("u", "r", items, 1)
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(5 * time.Minute)
	// Altering display expiry cannot extend the stored lifetime.
	old.ExpiresAt = now.Add(time.Hour)
	if _, err := confirmations.Consume(old.Token, "u", "r", items, 2); err == nil {
		t.Fatal("expired accepted")
	}
	fresh, _, err := confirmations.Prepare("u", "r", items, 2)
	if err != nil || fresh.Token == old.Token {
		t.Fatal("fresh confirmation not issued")
	}
	if _, err := confirmations.Consume(fresh.Token, "u", "r", items, 3); err != nil {
		t.Fatal(err)
	}
}

func TestOrderConfirmationConcurrentConsume(t *testing.T) {
	confirmations, _, items := confirmationFixture(t)
	confirmation, _, err := confirmations.Prepare("u", "r", items, 1)
	if err != nil {
		t.Fatal(err)
	}
	var successes atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := confirmations.Consume(confirmation.Token, "u", "r", items, 2); err == nil {
				successes.Add(1)
			}
		}()
	}
	wg.Wait()
	if successes.Load() != 1 || !reflect.DeepEqual(items, []CartItem{{ItemID: "a", Qty: 1}, {ItemID: "b", Qty: 1}}) {
		t.Fatal("approval not single-use or parameters mutated")
	}
}
