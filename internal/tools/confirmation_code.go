package tools

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"sync"
	"time"
)

// Never reissue a code during this process, even across users and actions. This
// keeps an old code from accidentally identifying a later approval record.
var confirmationCodePool = struct {
	sync.Mutex
	issued map[string]bool
}{issued: make(map[string]bool)}

func newConfirmationCode() (string, error) {
	confirmationCodePool.Lock()
	defer confirmationCodePool.Unlock()
	// Bound collision retries and fail closed if the finite code space is busy.
	for i := 0; i < 100; i++ {
		n, err := rand.Int(rand.Reader, big.NewInt(90000))
		if err != nil {
			return "", fmt.Errorf("generate confirmation code: %w", err)
		}
		code := fmt.Sprintf("%05d", 10000+n.Int64())
		if !confirmationCodePool.issued[code] {
			confirmationCodePool.issued[code] = true
			return code, nil
		}
	}
	return "", fmt.Errorf("confirmation code space unavailable")
}

var errConfirmationAttempts = errors.New("too many invalid confirmation attempts; wait five minutes before requesting another code")

// One budget covers all actions and fresh proposals in this session. Issuing a
// replacement code must not reset the budget and allow unlimited guessing.
type confirmationAttempts struct {
	mu       sync.Mutex
	failures int
	resetAt  time.Time
}

func (a *confirmationAttempts) check(now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !now.Before(a.resetAt) {
		a.failures = 0
		a.resetAt = time.Time{}
	}
	if a.failures >= 5 {
		return errConfirmationAttempts
	}
	return nil
}

func (a *confirmationAttempts) reject(now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.resetAt.IsZero() || !now.Before(a.resetAt) {
		a.failures = 0
		a.resetAt = now.Add(5 * time.Minute)
	}
	a.failures++
}
