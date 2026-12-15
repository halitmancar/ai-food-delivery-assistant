package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"sofra/internal/config"
	"sofra/internal/tools"
	"sofra/internal/ui"
)

type cartTransport func(*http.Request) (*http.Response, error)

func (f cartTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLLMCartResponse(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "test-model")
	for _, userID := range []string{"u_ok", "u_new", "u_lowbalance"} {
		t.Run(userID, func(t *testing.T) {
			want, err := cartResponse("../../data", userID)
			if err != nil {
				t.Fatal(err)
			}
			calls := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				var output string
				switch calls {
				case 0:
					output = `{"type":"function_call","call_id":"c1","name":"get_cart","arguments":"{\"user_id\":\"` + userID + `\"}"}`
				case 1:
					if cart, ok := want.Blocks[0].(ui.CartSummary); ok {
						output = `{"type":"function_call","call_id":"c2","name":"get_menu","arguments":"{\"restaurant_id\":\"` + cart.RestaurantID + `\"}"}`
					}
				case 2:
					cartStore, err := tools.LoadCarts("../../data")
					if err != nil {
						t.Fatal(err)
					}
					cart, err := cartStore.GetCart(userID)
					if err != nil {
						t.Fatal(err)
					}
					args, err := json.Marshal(map[string]any{"user_id": userID, "restaurant_id": cart.RestaurantID, "items": cart.Items})
					if err != nil {
						t.Fatal(err)
					}
					item, err := json.Marshal(map[string]string{"type": "function_call", "call_id": "c3", "name": "quote_checkout", "arguments": string(args)})
					if err != nil {
						t.Fatal(err)
					}
					output = string(item)
				}
				if output == "" {
					t.Fatal("unexpected completion request")
				}
				calls++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + output + `]}`)), Header: make(http.Header)}, nil
			})}
			got, err := llmResponse(context.Background(), testConfig(t), userID, "Sepetimde ne var?", client)
			if err != nil {
				t.Fatal(err)
			}
			expectedCalls := 1
			if _, ok := want.Blocks[0].(ui.CartSummary); ok {
				expectedCalls = 3
			}
			if calls != expectedCalls {
				t.Fatalf("requests = %d, want %d", calls, expectedCalls)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("model path differs from grounded offline output: %+v", got)
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			var out bytes.Buffer
			if err := encoder.Encode(&out, got); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestLLMFailureProducesErrorUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test-key")
	client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(`{}`)), Header: make(http.Header)}, nil
	})}
	response, err := llmResponse(context.Background(), testConfig(t), "u_ok", "What is in my cart?", client)
	if err == nil || response.Audit.Decision != "refused" {
		t.Fatal("API failure claimed success")
	}
	if _, ok := response.Blocks[0].(ui.Error); !ok {
		t.Fatal("missing error block")
	}
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := encoder.Encode(&out, response); err != nil {
		t.Fatal(err)
	}
}

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg, err := config.New("../../data", config.DefaultNow)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}
