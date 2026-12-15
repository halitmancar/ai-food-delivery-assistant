package tools

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"time"
)

// TipPayment records one mock charge. Later tips append new payments rather
// than editing earlier amounts or changing the order's original total.
type TipPayment struct {
	ID        string
	UserID    string
	OrderID   string
	AmountTRY int64
	WalletTRY int64
	CardTRY   int64
	CreatedAt time.Time
}

// TipResult distinguishes eligibility, a pending proposal, and execution.
// Only a non-nil Payment means that a tip was charged in mock state.
type TipResult struct {
	Eligibility  TipEligibility
	Confirmation *OrderConfirmation
	Payment      *TipPayment
}

type tipConfirmationRecord struct {
	userID      string
	eligibility TipEligibility
	paymentID   string
	issuedAt    time.Time
	expiresAt   time.Time
	turn        uint64
}

func (s *OrderSession) PrepareTip(orderID string, amountTRY int64, turn uint64) (TipResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prepareTip(orderID, amountTRY, turn)
}

func (s *OrderSession) prepareTip(orderID string, amountTRY int64, turn uint64) (TipResult, error) {
	eligibility, err := s.checkTip(orderID, amountTRY)
	result := TipResult{Eligibility: eligibility}
	if err != nil || eligibility.Requirement != "" {
		return result, err
	}
	if s.now == nil {
		return TipResult{}, fmt.Errorf("tip confirmation requires a simulation clock")
	}
	now := s.now()
	if now.IsZero() {
		return TipResult{}, fmt.Errorf("tip confirmation requires a simulation clock")
	}
	if err := s.confirmations.attempts.check(now); err != nil {
		return TipResult{}, err
	}
	var nonce [32]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return TipResult{}, fmt.Errorf("generate tip nonce: %w", err)
	}
	token, err := newConfirmationCode()
	if err != nil {
		return TipResult{}, err
	}
	if s.pendingTips == nil {
		s.pendingTips = make(map[string]tipConfirmationRecord)
	}
	key := sha256.Sum256([]byte("add_tip:" + hex.EncodeToString(nonce[:])))
	paymentID := hex.EncodeToString(key[:])
	for _, payment := range s.tipPayments {
		if payment.ID == paymentID {
			return TipResult{}, fmt.Errorf("tip nonce already executed")
		}
	}
	expiresAt := now.Add(5 * time.Minute)
	s.pendingTips[token] = tipConfirmationRecord{userID: s.userID, eligibility: eligibility, paymentID: paymentID, issuedAt: now, expiresAt: expiresAt, turn: turn}
	result.Confirmation = &OrderConfirmation{Token: token, ExpiresAt: expiresAt}
	return result, nil
}

// ConfirmTip requires an explicit confirmation on a later trusted user turn.
// The lock covers current gate checks, token consumption, wallet deduction and
// payment recording. Invalid tokens never execute; eligible requests get a fresh
// proposal. Payment/CardTRY represents a mock charge, not a bank API request.
func (s *OrderSession) ConfirmTip(token, orderID string, amountTRY int64, turn uint64) (TipResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	eligibility, err := s.checkTip(orderID, amountTRY)
	if err != nil || eligibility.Requirement != "" {
		delete(s.pendingTips, token)
		return TipResult{Eligibility: eligibility}, err
	}
	if s.now == nil {
		return TipResult{}, fmt.Errorf("tip confirmation requires a simulation clock")
	}
	now := s.now()
	if err := s.confirmations.attempts.check(now); err != nil {
		return TipResult{}, err
	}
	record, exists := s.pendingTips[token]
	if !exists || record.userID != s.userID || record.eligibility != eligibility || turn <= record.turn || now.Before(record.issuedAt) || !now.Before(record.expiresAt) {
		delete(s.pendingTips, token)
		s.confirmations.attempts.reject(now)
		return s.prepareTip(orderID, amountTRY, turn)
	}
	payment := TipPayment{ID: record.paymentID, UserID: s.userID, OrderID: orderID, AmountTRY: amountTRY, WalletTRY: eligibility.WalletTRY, CardTRY: eligibility.CardTRY, CreatedAt: now}
	user := s.userStore.usersByID[s.userID]
	user.WalletBalanceTRY -= payment.WalletTRY
	delete(s.pendingTips, token)
	s.userStore.usersByID[s.userID] = user
	s.tipPayments = append(s.tipPayments, payment)
	return TipResult{Eligibility: eligibility, Payment: &payment}, nil
}

// TipPayments returns independent records for this session's selected user.
func (s *OrderSession) TipPayments() []TipPayment {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.tipPayments)
}
