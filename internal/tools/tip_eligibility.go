package tools

import (
	"fmt"
	"time"
)

// TipEligibility is a read-only gate result, never approval to charge a tip.
// Payment amounts are whole TL. A successful check still needs confirmation.
type TipEligibility struct {
	Order       Order
	AmountTRY   int64
	Requirement string
	WalletTRY   int64
	CardTRY     int64
}

func (s *OrderSession) CheckTip(orderID string, amountTRY int64) (TipEligibility, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.checkTip(orderID, amountTRY)
}

// checkTip requires the session lock, including during confirmation.
func (s *OrderSession) checkTip(orderID string, amountTRY int64) (TipEligibility, error) {
	order, err := s.orderStore.GetOrder(s.userID, orderID)
	if err != nil {
		return TipEligibility{}, err
	}
	result := TipEligibility{Order: order, AmountTRY: amountTRY}
	switch order.Status {
	case "cancelled":
		result.Requirement = "tip_window_expired"
		return result, nil
	case "delivered":
		if s.now == nil {
			return TipEligibility{}, fmt.Errorf("tip eligibility requires a simulation clock")
		}
		now := s.now()
		if now.IsZero() {
			return TipEligibility{}, fmt.Errorf("tip eligibility requires a simulation clock")
		}
		delivered, err := time.ParseInLocation(time.DateOnly, order.Date, now.Location())
		if err != nil {
			return TipEligibility{}, fmt.Errorf("parse delivery date: %w", err)
		}
		// Fixtures have no delivery timestamp. Use calendar dates and include day 7.
		today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		if delivered.After(today) {
			return TipEligibility{}, fmt.Errorf("delivery date is in the future")
		}
		if today.After(delivered.AddDate(0, 0, 7)) {
			result.Requirement = "tip_window_expired"
			return result, nil
		}
	case "received":
		// Sofra allows tips before delivery.
	default:
		return TipEligibility{}, fmt.Errorf("unsupported order status %q for tipping", order.Status)
	}
	capTRY := min(order.TotalTRY, int64(500))
	if amountTRY <= 0 || amountTRY > capTRY {
		return TipEligibility{}, fmt.Errorf("tip amount must be positive and at most %d TL", capTRY)
	}
	user, err := s.userStore.GetUser(s.userID)
	if err != nil {
		return TipEligibility{}, err
	}
	result.WalletTRY, result.CardTRY, err = splitPayment(user, amountTRY)
	if err == errInsufficientFunds {
		result.Requirement = "sufficient_funds"
		return result, nil
	}
	if err != nil {
		return TipEligibility{}, err
	}
	return result, nil
}
