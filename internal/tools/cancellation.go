package tools

import (
	"fmt"
	"time"
)

// CancellationResult contains a proposal, a failed gate, or the updated order.
type CancellationResult struct {
	Order        Order
	Requirement  string
	Confirmation *OrderConfirmation
	Cancelled    bool
}

type cancellationRecord struct {
	userID    string
	order     Order
	issuedAt  time.Time
	expiresAt time.Time
	turn      uint64
}

// LatestOrderID refuses tied dates rather than guessing from fixture order.
func (s *OrderSession) LatestOrderID() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	orders, err := s.orderStore.ListOrders(s.userID)
	if err != nil {
		return "", err
	}
	if len(orders) == 0 {
		return "", fmt.Errorf("there are no orders")
	}
	if len(orders) > 1 && orders[0].Date == orders[1].Date {
		return "", fmt.Errorf("multiple orders share the latest date; specify an order ID")
	}
	return orders[0].OrderID, nil
}

func (s *OrderSession) PrepareCancellation(orderID string, turn uint64) (CancellationResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prepareCancellation(orderID, turn)
}

func (s *OrderSession) prepareCancellation(orderID string, turn uint64) (CancellationResult, error) {
	order, err := s.orderStore.GetOrder(s.userID, orderID)
	if err != nil {
		return CancellationResult{}, err
	}
	if order.Status != "received" {
		return CancellationResult{Order: order, Requirement: "not_cancellable"}, nil
	}
	now := s.now()
	if now.IsZero() {
		return CancellationResult{}, fmt.Errorf("confirmation requires a simulation clock")
	}
	if err := s.confirmations.attempts.check(now); err != nil {
		return CancellationResult{}, err
	}
	token, err := newConfirmationCode()
	if err != nil {
		return CancellationResult{}, err
	}
	if s.cancellations == nil {
		s.cancellations = make(map[string]cancellationRecord)
	}
	expiresAt := now.Add(5 * time.Minute)
	s.cancellations[token] = cancellationRecord{userID: s.userID, order: order, issuedAt: now, expiresAt: expiresAt, turn: turn}
	return CancellationResult{Order: order, Confirmation: &OrderConfirmation{Token: token, ExpiresAt: expiresAt}}, nil
}

// ConfirmCancellation atomically validates and consumes a cancel-only token and
// changes status. It does not infer or execute refunds from missing payment data.
func (s *OrderSession) ConfirmCancellation(token, orderID string, turn uint64) (CancellationResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	index, err := s.orderStore.orderIndex(s.userID, orderID)
	if err != nil {
		return CancellationResult{}, err
	}
	order := s.orderStore.ordersByUserID[s.userID][index]
	if order.Status != "received" {
		return CancellationResult{Order: order, Requirement: "not_cancellable"}, nil
	}
	record, exists := s.cancellations[token]
	now := s.now()
	if err := s.confirmations.attempts.check(now); err != nil {
		return CancellationResult{}, err
	}
	if !exists || record.userID != s.userID || record.order != order || turn <= record.turn || now.Before(record.issuedAt) || !now.Before(record.expiresAt) {
		delete(s.cancellations, token)
		s.confirmations.attempts.reject(now)
		return s.prepareCancellation(orderID, turn)
	}
	delete(s.cancellations, token)
	order.Status = "cancelled"
	s.orderStore.ordersByUserID[s.userID][index] = order
	return CancellationResult{Order: order, Cancelled: true}, nil
}
