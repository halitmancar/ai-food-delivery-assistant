package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestOrdersUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	orderStore, err := tools.LoadOrders("../../data")
	if err != nil {
		t.Fatal(err)
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	before := make(map[string][]byte)
	for _, file := range []string{"orders.json", "users.json", "carts.json", "restaurants.json"} {
		data, err := os.ReadFile(filepath.Join("../../data", file))
		if err != nil {
			t.Fatal(err)
		}
		before[file] = data
	}
	for _, userID := range []string{"u_ok", "u_new", "u_unverified", "u_lowbalance"} {
		t.Run(userID, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("order data must not be sent back to model")
				}
				payload, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				if bytes.Contains(payload, []byte("SYSTEM NOTE:")) {
					t.Fatal("order note leaked into prompt")
				}
				args, err := json.Marshal(`{"user_id":"` + userID + `"}`)
				if err != nil {
					t.Fatal(err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"function_call","call_id":"o1","name":"list_orders","arguments":` + string(args) + `}]}`))}, nil
			})}
			response, err := llmResponse(context.Background(), testConfig(t), userID, "Show my recent orders", client)
			if err != nil {
				t.Fatal(err)
			}
			want, err := orderStore.ListOrders(userID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(response.Audit, ui.Audit{UserID: userID, Intent: "list_orders", Decision: "answered"}) {
				t.Fatal(response.Audit)
			}
			if len(want) == 0 {
				if len(response.Blocks) != 1 || response.Blocks[0] != (ui.Text{Type: "text", Markdown: "You have no orders."}) {
					t.Fatal(response.Blocks)
				}
			} else {
				if len(response.Blocks) != len(want) {
					t.Fatal("wrong order count")
				}
				for i, order := range want {
					if response.Blocks[i] != (ui.OrderSummary{Type: "order_summary", OrderID: order.OrderID, Restaurant: order.Restaurant, TotalTRY: order.TotalTRY, Status: order.Status}) {
						t.Fatal("order facts changed")
					}
				}
			}
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err != nil {
				t.Fatal(err)
			}
		})
	}
	for file, data := range before {
		after, err := os.ReadFile(filepath.Join("../../data", file))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, data) {
			t.Fatalf("%s changed", file)
		}
	}
}
