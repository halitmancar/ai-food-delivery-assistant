package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
)

func TestPlaceOrderToolValidation(t *testing.T) {
	const valid = `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}],"idempotency_key":null,"confirm_token":null}`
	for _, tc := range []struct {
		name, args string
		wantErr    bool
	}{
		{"proposal", valid, false},
		{"supplied code only reproposes", strings.Replace(valid, `"confirm_token":null`, `"confirm_token":"12345"`, 1), false},
		{"other user", strings.Replace(valid, "u_ok", "u_new", 1), true},
		{"changed restaurant", strings.Replace(valid, "rst_04", "rst_03", 1), true},
		{"changed quantity", strings.Replace(valid, `"qty":1`, `"qty":2`, 1), true},
		{"invented key", strings.Replace(valid, `"idempotency_key":null`, `"idempotency_key":"model-key"`, 1), true},
		{"missing token field", strings.Replace(valid, `,"confirm_token":null`, "", 1), true},
		{"extra field", strings.Replace(valid, `"user_id"`, `"approved":true,"user_id"`, 1), true},
		{"named scope in cart router", strings.Replace(valid, `"user_id"`, `"scope":"replace","user_id"`, 1), true},
		{"null scope in cart router", strings.Replace(valid, `"user_id"`, `"scope":null,"user_id"`, 1), true},
		{"trailing input", valid + `{}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cartStore, err := tools.LoadCarts("../../data")
			if err != nil {
				t.Fatal(err)
			}
			before, err := cartStore.GetCart("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			requests := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				var payload struct {
					Tools []struct{ Name string }
					Input []struct{ Content string }
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				found := false
				for _, definition := range payload.Tools {
					found = found || definition.Name == "place_order"
				}
				if !found || !strings.Contains(payload.Input[0].Content, "current_cart") {
					t.Fatal("missing tool or current cart context")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + call("p1", "place_order", tc.args) + `]}`))}, nil
			})}
			result, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), "u_ok", "Kadıköy", "Order my cart", cartStore, nil, nil, nil, nil)
			if (err != nil) != tc.wantErr {
				t.Fatalf("result %+v error %v", result, err)
			}
			if !tc.wantErr && result.Decision != "order_cart" {
				t.Fatalf("unexpected result %+v", result)
			}
			after, err := cartStore.GetCart("u_ok")
			if err != nil || !reflect.DeepEqual(before, after) || requests != 1 {
				t.Fatal("proposal changed cart or made extra requests")
			}
		})
	}
}
