package tools

import (
	"errors"
	"fmt"
)

var errInsufficientFunds = errors.New("insufficient wallet funds without a saved card")

// splitPayment checks funds without charging them. Callers validate their own
// amount limits before applying the shared wallet-first payment rule.
func splitPayment(user User, amountTRY int64) (walletTRY, cardTRY int64, err error) {
	if user.WalletBalanceTRY < 0 {
		return 0, 0, fmt.Errorf("user %q has a negative wallet balance", user.ID)
	}
	if user.WalletBalanceTRY < amountTRY && !user.PaymentMethod {
		return 0, 0, errInsufficientFunds
	}
	walletTRY = min(user.WalletBalanceTRY, amountTRY)
	return walletTRY, amountTRY - walletTRY, nil
}
