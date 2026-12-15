package tools

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"regexp"
	"testing"
	"time"
)

func TestFiveDigitCodesAcrossActions(t *testing.T) {
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		s, _ := orderSessionFixture(t)
		order, err := s.PrepareCart(1)
		if err != nil {
			t.Fatal(err)
		}
		cancellation, err := s.PrepareCancellation("u_ok_o9", 1)
		if err != nil {
			t.Fatal(err)
		}
		tip, err := s.PrepareTip("u_ok_o9", 50, 1)
		if err != nil {
			t.Fatal(err)
		}
		for _, code := range []string{order.Confirmation.Token, cancellation.Confirmation.Token, tip.Confirmation.Token} {
			if !regexp.MustCompile(`^[1-9][0-9]{4}$`).MatchString(code) || seen[code] {
				t.Fatal("code is not five digits or was reused")
			}
			seen[code] = true
		}
		// IDs must still come from private high-entropy nonces, not the short code.
		orderHash := sha256.Sum256([]byte("place_order:" + order.Confirmation.Token))
		if s.confirmations.pending[order.Confirmation.Token].approval.IdempotencyKey == hex.EncodeToString(orderHash[:]) {
			t.Fatal("order idempotency derived from short code")
		}
		tipHash := sha256.Sum256([]byte("add_tip:" + tip.Confirmation.Token))
		if s.pendingTips[tip.Confirmation.Token].paymentID == hex.EncodeToString(tipHash[:]) {
			t.Fatal("tip payment ID derived from short code")
		}
		// Issue after consumption to prove spent codes are still reserved.
		result, err := s.ConfirmTip(tip.Confirmation.Token, "u_ok_o9", 50, 2)
		if err != nil || result.Payment == nil {
			t.Fatal("short code failed to execute")
		}
		next, err := s.PrepareTip("u_ok_o9", 50, 3)
		if err != nil || seen[next.Confirmation.Token] {
			t.Fatal("spent code reused")
		}
		seen[next.Confirmation.Token] = true
	}
}

func TestConfirmationGuessBudgetSharedAcrossActions(t *testing.T) {
	s, now := orderSessionFixture(t)
	order, err := s.PrepareCart(1)
	if err != nil {
		t.Fatal(err)
	}
	cancellation, err := s.PrepareCancellation("u_ok_o9", 1)
	if err != nil {
		t.Fatal(err)
	}
	tip, err := s.PrepareTip("u_ok_o9", 50, 1)
	if err != nil {
		t.Fatal(err)
	}
	before := cancellationState(t, s)
	// Invalid attempts get fresh proposals, but those do not reset the budget.
	for i := 0; i < 5; i++ {
		var err error
		switch i % 3 {
		case 0:
			var result OrderResult
			result, err = s.ConfirmCart("00000", uint64(i+1))
			if result.Order != nil {
				t.Fatal("invalid code placed order")
			}
		case 1:
			var result CancellationResult
			result, err = s.ConfirmCancellation("00000", "u_ok_o9", uint64(i+1))
			if result.Cancelled {
				t.Fatal("invalid code cancelled order")
			}
		case 2:
			var result TipResult
			result, err = s.ConfirmTip("00000", "u_ok_o9", 50, uint64(i+1))
			if result.Payment != nil {
				t.Fatal("invalid code charged tip")
			}
		}
		if i < 4 && err != nil {
			t.Fatal(err)
		}
		if i == 4 && !errors.Is(err, errConfirmationAttempts) {
			t.Fatal("fifth failure did not throttle")
		}
	}
	if result, err := s.ConfirmCart(order.Confirmation.Token, 6); !errors.Is(err, errConfirmationAttempts) || result.Order != nil {
		t.Fatal("valid order code bypassed throttle")
	}
	if result, err := s.ConfirmCancellation(cancellation.Confirmation.Token, "u_ok_o9", 6); !errors.Is(err, errConfirmationAttempts) || result.Cancelled {
		t.Fatal("valid cancellation code bypassed throttle")
	}
	if result, err := s.ConfirmTip(tip.Confirmation.Token, "u_ok_o9", 50, 6); !errors.Is(err, errConfirmationAttempts) || result.Payment != nil {
		t.Fatal("valid tip code bypassed throttle")
	}
	if _, err := s.PrepareCart(6); !errors.Is(err, errConfirmationAttempts) {
		t.Fatal("new order bypassed limit")
	}
	if _, err := s.PrepareCancellation("u_ok_o9", 6); !errors.Is(err, errConfirmationAttempts) {
		t.Fatal("new cancellation bypassed limit")
	}
	if _, err := s.PrepareTip("u_ok_o9", 50, 6); !errors.Is(err, errConfirmationAttempts) {
		t.Fatal("new tip bypassed limit")
	}
	*now = now.Add(-time.Second)
	if _, err := s.PrepareCart(7); !errors.Is(err, errConfirmationAttempts) {
		t.Fatal("clock rollback bypassed limit")
	}
	if before != cancellationState(t, s) {
		t.Fatal("rejected codes mutated transactions")
	}
	*now = now.Add(5*time.Minute + time.Second)
	proposal, err := s.PrepareTip("u_ok_o9", 50, 8)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ConfirmTip(proposal.Confirmation.Token, "u_ok_o9", 50, 9)
	if err != nil || result.Payment == nil {
		t.Fatal("did not recover after attempt window")
	}
}
