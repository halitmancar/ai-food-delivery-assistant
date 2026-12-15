package tools

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

var ErrInvalidConfirmation = errors.New("invalid order confirmation")

// OrderConfirmation is a display copy, never the authority for verification.
type OrderConfirmation struct {
	Token     string
	ExpiresAt time.Time
}

// OrderApproval binds a place_order approval to exact parameters and amounts.
// Receiving this value does not execute a transaction.
type OrderApproval struct {
	UserID         string
	RestaurantID   string
	Items          []CartItem
	Address        string
	District       string
	Quote          CheckoutQuote
	WalletTRY      int64
	CardTRY        int64
	IdempotencyKey string
}

type orderConfirmationRecord struct {
	approval  OrderApproval
	issuedAt  time.Time
	expiresAt time.Time
	turn      uint64
}

// OrderConfirmations holds process-local place_order approvals. The clock and
// monotonically increasing turn numbers must come from the trusted application,
// never model arguments. Restarting the process invalidates all pending tokens.
type OrderConfirmations struct {
	attempts confirmationAttempts
	mu       sync.Mutex
	checkout *Checkout
	now      func() time.Time
	pending  map[string]orderConfirmationRecord
}

func NewOrderConfirmations(checkout *Checkout, now func() time.Time) *OrderConfirmations {
	return &OrderConfirmations{checkout: checkout, now: now, pending: make(map[string]orderConfirmationRecord)}
}

// Prepare runs gates before issuing a five-minute token. A blocked result has
// no confirmation. The returned eligibility is informational and cannot mint tokens.
func (s *OrderConfirmations) Prepare(userID, restaurantID string, items []CartItem, turn uint64) (*OrderConfirmation, OrderEligibility, error) {
	eligibility, err := s.checkout.CheckOrder(userID, restaurantID, items)
	if err != nil || eligibility.Requirement != "" {
		return nil, eligibility, err
	}
	approval, err := s.snapshot(userID, restaurantID, items, eligibility)
	if err != nil {
		return nil, OrderEligibility{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if now.IsZero() {
		return nil, OrderEligibility{}, fmt.Errorf("confirmation requires a simulation clock")
	}
	if err := s.attempts.check(now); err != nil {
		return nil, OrderEligibility{}, err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, OrderEligibility{}, fmt.Errorf("generate confirmation nonce: %w", err)
	}
	token, err := newConfirmationCode()
	if err != nil {
		return nil, OrderEligibility{}, err
	}
	// Domain separation binds the idempotency key to this action and server nonce.
	key := sha256.Sum256([]byte("place_order:" + hex.EncodeToString(nonce[:])))
	approval.IdempotencyKey = hex.EncodeToString(key[:])
	expiresAt := now.Add(5 * time.Minute)
	s.pending[token] = orderConfirmationRecord{approval: approval, issuedAt: now, expiresAt: expiresAt, turn: turn}
	return &OrderConfirmation{Token: token, ExpiresAt: expiresAt}, eligibility, nil
}

// Consume must only be called for an explicit confirmation on a later user turn.
// It rechecks current gates and amounts, then atomically removes the token.
// Invalid attempts never return an approval; changed/expired records are revoked.
// Execution and durable idempotency must later be committed together by the caller.
func (s *OrderConfirmations) Consume(token, userID, restaurantID string, items []CartItem, turn uint64) (OrderApproval, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if err := s.attempts.check(now); err != nil {
		return OrderApproval{}, err
	}
	record, exists := s.pending[token]
	if !exists || record.approval.UserID != userID {
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	if now.Before(record.issuedAt) || !now.Before(record.expiresAt) {
		delete(s.pending, token)
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	if turn <= record.turn {
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	eligibility, err := s.checkout.CheckOrder(userID, restaurantID, items)
	if err != nil || eligibility.Requirement != "" {
		delete(s.pending, token)
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	current, err := s.snapshot(userID, restaurantID, items, eligibility)
	if err != nil {
		delete(s.pending, token)
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	approved := record.approval
	if current.RestaurantID != approved.RestaurantID || !slices.Equal(current.Items, approved.Items) || current.Address != approved.Address || current.District != approved.District || current.Quote != approved.Quote || current.WalletTRY != approved.WalletTRY || current.CardTRY != approved.CardTRY {
		delete(s.pending, token)
		s.attempts.reject(now)
		return OrderApproval{}, ErrInvalidConfirmation
	}
	delete(s.pending, token)
	return approved, nil
}

func (s *OrderConfirmations) snapshot(userID, restaurantID string, items []CartItem, eligibility OrderEligibility) (OrderApproval, error) {
	user, err := s.checkout.userStore.GetUser(userID)
	if err != nil {
		return OrderApproval{}, err
	}
	// Reordering or splitting identical items does not change transaction scope.
	quantities := make(map[string]int)
	for _, item := range items {
		if item.Qty > math.MaxInt-quantities[item.ItemID] {
			return OrderApproval{}, fmt.Errorf("item quantity is too large")
		}
		quantities[item.ItemID] += item.Qty
	}
	canonical := make([]CartItem, 0, len(quantities))
	for id, qty := range quantities {
		canonical = append(canonical, CartItem{ItemID: id, Qty: qty})
	}
	slices.SortFunc(canonical, func(a, b CartItem) int { return strings.Compare(a.ItemID, b.ItemID) })
	return OrderApproval{UserID: userID, RestaurantID: restaurantID, Items: canonical, Address: user.Address, District: user.District, Quote: *eligibility.Quote, WalletTRY: eligibility.WalletTRY, CardTRY: eligibility.CardTRY}, nil
}
