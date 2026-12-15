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

func TestOrderReadRejectsInvalidCalls(t *testing.T) {
	store, err := tools.LoadOrders("../../data")
	if err != nil {
		t.Fatal(err)
	}
	for _, args := range []string{`{"user_id":"u_new"}`, `{"user_id":null}`, `{}`, `{"user_id":"u_ok","order_id":"u_ok_o9"}`, `{"restaurant_id":"u_ok"}`} {
		t.Run(args, func(t *testing.T) {
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + call("o1", "list_orders", args) + `]}`))}, nil
			})}
			_, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_ok", "Kadıköy", "Show my orders", nil, nil, nil, store, nil)
			if err == nil {
				t.Fatal("invalid call accepted")
			}
		})
	}
}
