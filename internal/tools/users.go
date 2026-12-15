package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// User describes one user in the supplied dataset.
type User struct {
	ID               string `json:"id"`
	DisplayName      string `json:"display_name"`
	WalletBalanceTRY int64  `json:"wallet_balance_try"`
	PaymentMethod    bool   `json:"payment_method"`
	AgeVerified      bool   `json:"age_verified"`
	Address          string `json:"address"`
	District         string `json:"district"`
}

// UserStore keeps loaded users in memory, indexed by their unique IDs.
type UserStore struct {
	usersByID map[string]User
}

// LoadUsers reads users.json without changing the original file.
func LoadUsers(dataDir string) (*UserStore, error) {
	path := filepath.Join(dataDir, "users.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read users: %w", err)
	}

	// The file contains an object with a "users" array, not a bare array.
	var document struct {
		Users []User `json:"users"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("decode users: %w", err)
	}
	if len(document.Users) == 0 {
		return nil, fmt.Errorf("users dataset must contain at least one user")
	}

	userStore := &UserStore{usersByID: make(map[string]User)}
	for _, user := range document.Users {
		if user.ID == "" {
			return nil, fmt.Errorf("user ID must not be empty")
		}
		if _, exists := userStore.usersByID[user.ID]; exists {
			return nil, fmt.Errorf("duplicate user ID %q", user.ID)
		}
		userStore.usersByID[user.ID] = user
	}

	return userStore, nil
}

// GetUser looks up a user by ID. It returns a copy, so a caller cannot change
// stored account state simply by modifying the returned value.
func (s *UserStore) GetUser(userID string) (User, error) {
	user, exists := s.usersByID[userID]
	if !exists {
		return User{}, fmt.Errorf("user %q not found", userID)
	}
	return user, nil
}
