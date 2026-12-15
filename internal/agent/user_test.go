package agent

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestUserReadWorkflow(t *testing.T) {
	store, err := tools.LoadUsers("../../data")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, args       string
		noStore, wantErr bool
	}{
		{"selected user", `{"user_id":"u_ok"}`, false, false},
		{"other user", `{"user_id":"u_new"}`, false, true},
		{"missing ID", `{}`, false, true},
		{"null ID", `{"user_id":null}`, false, true},
		{"extra field", `{"user_id":"u_ok","wallet_balance_try":999}`, false, true},
		{"missing store", `{"user_id":"u_ok"}`, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("user data must not require model completion")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + call("user1", "get_user", tc.args) + `]}`))}, nil
			})}
			userStore := store
			if tc.noStore {
				userStore = nil
			}
			result, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_ok", "Kadıköy", "Show my account details", nil, nil, nil, nil, userStore)
			if (err != nil) != tc.wantErr {
				t.Fatalf("result %+v, error %v", result, err)
			}
			if !tc.wantErr {
				user, err := store.GetUser("u_ok")
				if err != nil || result.Decision != "user_details" || result.User == nil || *result.User != user {
					t.Fatal("incorrect account result")
				}
				result.User.WalletBalanceTRY = 0
				after, err := store.GetUser("u_ok")
				if err != nil || after != user {
					t.Fatal("read exposes mutable user data")
				}
			}
		})
	}
}
