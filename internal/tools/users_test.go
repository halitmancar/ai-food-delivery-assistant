package tools

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadSuppliedUsers(t *testing.T) {
	userStore, err := LoadUsers(filepath.Join("..", "..", "data"))
	if err != nil {
		t.Fatal(err)
	}

	user, err := userStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if user.DisplayName != "Deniz Yılmaz" || user.District != "Kadıköy" ||
		user.WalletBalanceTRY != 800 || !user.PaymentMethod || !user.AgeVerified {
		t.Fatalf("unexpected user: %+v", user)
	}

	lowBalance, err := userStore.GetUser("u_lowbalance")
	if err != nil {
		t.Fatal(err)
	}
	if lowBalance.WalletBalanceTRY != 30 || lowBalance.PaymentMethod {
		t.Fatalf("unexpected low-balance account: %+v", lowBalance)
	}

	if _, err := userStore.GetUser("missing"); err == nil {
		t.Fatal("expected an error for an unknown user")
	}

	user.WalletBalanceTRY = 0
	unchanged, err := userStore.GetUser("u_ok")
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.WalletBalanceTRY != 800 {
		t.Fatal("changing a returned user changed the stored account")
	}
}

func TestLoadUsersRejectsInvalidData(t *testing.T) {
	cases := map[string]string{
		"malformed JSON": `{"users":`,
		"missing users":  `{}`,
		"empty users":    `{"users":[]}`,
		"missing ID":     `{"users":[{"display_name":"Test"}]}`,
		"duplicate ID":   `{"users":[{"id":"same"},{"id":"same"}]}`,
		"wrong type":     `{"users":[{"id":"test","payment_method":"yes"}]}`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "users.json"), []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := LoadUsers(dir); err == nil {
				t.Fatal("expected invalid data to be rejected")
			}
		})
	}
}

func TestLoadUsersMissingFile(t *testing.T) {
	if _, err := LoadUsers(t.TempDir()); err == nil {
		t.Fatal("expected an error for a missing users.json")
	}
}
