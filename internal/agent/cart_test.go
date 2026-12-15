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

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func call(id, name, arguments string) string {
	b, _ := json.Marshal(FunctionCall{Type: "function_call", CallID: id, Name: name, Arguments: arguments})
	return string(b)
}

const ready = `{"type":"message","content":[{"type":"output_text","text":"CART_READY"}]}`

func TestReadCartLoop(t *testing.T) {
	getCart := call("c1", "get_cart", `{"user_id":"u_ok"}`)
	getMenu := call("c2", "get_menu", `{"restaurant_id":"rst_04"}`)
	quoteArgs := `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}]}`
	getQuote := call("c3", "quote_checkout", quoteArgs)
	for _, tt := range []struct {
		name, user string
		outputs    []string
		wantErr    bool
	}{
		{"populated", "u_ok", []string{getCart, getMenu, getQuote}, false},
		{"skipped quote", "u_ok", []string{getCart, getMenu, ready}, true},
		{"late scope decision", "u_ok", []string{getCart, `{"type":"message","content":[{"type":"output_text","text":"OUT_OF_SCOPE"}]}`}, true},
		{"quote before menu", "u_ok", []string{getCart, getQuote}, true},
		{"changed quantity", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", strings.ReplaceAll(quoteArgs, `"qty":1`, `"qty":2`))}, true},
		{"quote other user", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", strings.ReplaceAll(quoteArgs, "u_ok", "u_new"))}, true},
		{"quote other restaurant", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", strings.ReplaceAll(quoteArgs, "rst_04", "rst_01"))}, true},
		{"quote changed item", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", strings.ReplaceAll(quoteArgs, "itm_014", "itm_001"))}, true},
		{"quote empty items", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[]}`)}, true},
		{"quote extra nested field", "u_ok", []string{getCart, getMenu, call("c3", "quote_checkout", strings.ReplaceAll(quoteArgs, `"qty":1`, `"qty":1,"price_try":0`))}, true},
		{"empty", "u_lowbalance", []string{call("c1", "get_cart", `{"user_id":"u_lowbalance"}`)}, false},
		{"missing user", "missing", []string{call("c1", "get_cart", `{"user_id":"missing"}`)}, true},
		{"early answer", "u_ok", []string{ready}, true},
		{"skipped menu", "u_ok", []string{getCart, ready}, true},
		{"other user", "u_ok", []string{call("c1", "get_cart", `{"user_id":"u_new"}`)}, true},
		{"other restaurant", "u_ok", []string{getCart, call("c2", "get_menu", `{"restaurant_id":"rst_01"}`)}, true},
		{"incomplete order tool arguments", "u_ok", []string{call("c1", "place_order", `{"user_id":"u_ok"}`)}, true},
		{"order after read", "u_ok", []string{getCart, call("p1", "place_order", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}],"idempotency_key":null,"confirm_token":null}`)}, true},
		{"extra arguments", "u_ok", []string{call("c1", "get_cart", `{"user_id":"u_ok","other":"x"}`)}, true},
		{"invalid arguments", "u_ok", []string{call("c1", "get_cart", `bad`)}, true},
		{"multiple calls", "u_ok", []string{getCart + "," + getMenu}, true},
		{"missing call ID", "u_ok", []string{call("", "get_cart", `{"user_id":"u_ok"}`)}, true},
		{"reused call ID", "u_ok", []string{getCart, call("c1", "get_menu", `{"restaurant_id":"rst_04"}`)}, true},
		{"repeated cart", "u_ok", []string{getCart, call("c2", "get_cart", `{"user_id":"u_ok"}`)}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cartStore, err := tools.LoadCarts("../../data")
			if err != nil {
				t.Fatal(err)
			}
			restaurantStore, err := tools.LoadRestaurants("../../data")
			if err != nil {
				t.Fatal(err)
			}
			beforeCart, _ := cartStore.GetCart("u_ok")
			beforeMenu, _ := restaurantStore.GetMenu("rst_04")
			userStore, err := tools.LoadUsers("../../data")
			if err != nil {
				t.Fatal(err)
			}
			beforeUser, err := userStore.GetUser("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			checkout := tools.NewCheckout(userStore, restaurantStore)
			requests := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				if requests >= len(tt.outputs) {
					t.Fatal("unexpected extra API request")
				}
				var request struct {
					Input      []json.RawMessage `json:"input"`
					Store      bool              `json:"store"`
					ToolChoice map[string]string `json:"tool_choice"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				if request.Store {
					t.Fatal("response storage enabled")
				}
				if requests > 0 {
					expectedTool := "get_menu"
					if requests == 2 {
						expectedTool = "quote_checkout"
					}
					if request.ToolChoice["type"] != "function" || request.ToolChoice["name"] != expectedTool {
						t.Fatal("cart continuation did not require the next tool")
					}
					var output struct {
						Type, Output string
						CallID       string `json:"call_id"`
					}
					if err := json.Unmarshal(request.Input[len(request.Input)-1], &output); err != nil {
						t.Fatal(err)
					}
					if output.Type != "function_call_output" || output.CallID == "" {
						t.Fatal("missing correlated tool output")
					}
					if requests == 1 {
						var got tools.Cart
						if err := json.Unmarshal([]byte(output.Output), &got); err != nil {
							t.Fatal(err)
						}
						want, _ := cartStore.GetCart(tt.user)
						if !reflect.DeepEqual(got, want) {
							t.Fatal("cart result differs from store")
						}
					} else if requests == 2 {
						var got []tools.MenuItem
						if err := json.Unmarshal([]byte(output.Output), &got); err != nil {
							t.Fatal(err)
						}
						if !reflect.DeepEqual(got, beforeMenu) {
							t.Fatal("menu result differs from store")
						}
					}
					// Reasoning output must survive each continuation unchanged.
					if !strings.Contains(string(request.Input[3]), "encrypted_content") {
						t.Fatal("reasoning item lost")
					}
				}
				body := `{"status":"completed","output":[{"type":"reasoning","encrypted_content":"opaque"}`
				if tt.outputs[requests] != "" {
					body += "," + tt.outputs[requests]
				}
				body += "]}"
				requests++
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			read, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).ReadQuestion(context.Background(), tt.user, "Kadıköy", "Sepetimde ne var?", cartStore, restaurantStore, checkout, nil, nil)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error %v", err, tt.wantErr)
			}
			if !tt.wantErr {
				if requests != len(tt.outputs) {
					t.Fatalf("requests = %d, want %d", requests, len(tt.outputs))
				}
				want, _ := cartStore.GetCart(tt.user)
				if !reflect.DeepEqual(read.Cart, want) {
					t.Fatal("returned cart mismatch")
				}
				if len(read.Cart.Items) > 0 && (!reflect.DeepEqual(read.Menu, beforeMenu) || read.Quote == nil || read.Quote.TotalTRY != 175) {
					t.Fatal("returned menu mismatch")
				}
				if len(read.Cart.Items) == 0 && read.Quote != nil {
					t.Fatal("empty cart was quoted")
				}
			}
			afterCart, _ := cartStore.GetCart("u_ok")
			afterMenu, _ := restaurantStore.GetMenu("rst_04")
			afterUser, err := userStore.GetUser("u_ok")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(beforeUser, afterUser) {
				t.Fatal("quote changed user balance or payment data")
			}
			if !reflect.DeepEqual(beforeCart, afterCart) || !reflect.DeepEqual(beforeMenu, afterMenu) {
				t.Fatal("read loop mutated stores")
			}
		})
	}
}
