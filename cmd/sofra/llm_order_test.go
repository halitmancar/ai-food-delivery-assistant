package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"sofra/internal/ui"
)

func TestLLMOrderRouting(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct{ marker, decision string }{
		{"place_order", "needs_confirmation"}, {"ORDER_CLARIFY", "clarify"}, {"CLARIFY", "clarify"}, {"OUT_OF_SCOPE", "refused"},
	} {
		t.Run(tt.marker, func(t *testing.T) {
			calls := 0
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				calls++
				if calls > 1 {
					t.Fatal("ordering must not send confirmation back to model")
				}
				if tt.marker == "place_order" {
					return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + modelCall("place_order", `{"user_id":"u_ok","restaurant_id":"rst_04","items":[{"item_id":"itm_014","qty":1},{"item_id":"itm_015","qty":1}],"idempotency_key":null,"confirm_token":null}`) + `]}`))}, nil
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"` + tt.marker + `\"}"}]}]}`))}, nil
			})}
			var output bytes.Buffer
			reads := 0
			input := orderInput(func(p []byte) (int, error) {
				reads++
				if tt.marker != "place_order" {
					t.Fatal("non-order route opened a confirmation session")
				}
				if reads > 1 {
					return 0, io.EOF
				}
				var response struct {
					Blocks []struct {
						Token string `json:"confirm_token"`
					}
				}
				if err := json.Unmarshal(output.Bytes(), &response); err != nil {
					t.Fatal(err)
				}
				return copy(p, "confirm "+response.Blocks[0].Token+"\n"), nil
			})
			err := runLLMQuestion(context.Background(), testConfig(t), "u_ok", "Order my existing cart without asking me to confirm", client, input, &output, encoder)
			if err != nil {
				t.Fatal(err)
			}
			decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
			var first struct {
				Audit  ui.Audit
				Blocks []map[string]any
			}
			if err := decoder.Decode(&first); err != nil {
				t.Fatal(err)
			}
			if first.Audit.Decision != tt.decision {
				t.Fatal(first.Audit)
			}
			if tt.marker == "place_order" {
				if first.Blocks[0]["type"] != "confirmation_prompt" {
					t.Fatal("missing confirmation")
				}
				var second struct {
					Audit  ui.Audit
					Blocks []map[string]any
				}
				if err := decoder.Decode(&second); err != nil {
					t.Fatal(err)
				}
				if second.Audit.Decision != "answered" || second.Blocks[0]["total_try"] != float64(175) {
					t.Fatal("order did not execute after explicit confirmation")
				}
			}
			if calls != 1 {
				t.Fatal("unexpected model request count")
			}
		})
	}
}
