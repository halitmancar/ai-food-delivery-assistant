package agent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"sofra/internal/config"
)

func TestTipSelectionValidation(t *testing.T) {
	const valid = `{"user_id":"u_ok","target":"id","order_id":"u_ok_o9","amount_try":50,"confirm_token":null}`
	proposal := func(args string) string { return call("t1", "add_tip", args) }
	message := func(text string) string {
		data, err := json.Marshal(map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": text}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tc := range []struct{ name, output, target string }{
		{"explicit", proposal(valid), "id"},
		{"latest", proposal(`{"user_id":"u_ok","target":"latest","order_id":"","amount_try":50,"confirm_token":null}`), "latest"},
		{"clarify", message(`{"target":"clarify","order_id":"","amount_try":null}`), "clarify"},
		{"refused", message(`{"target":"refused","order_id":"","amount_try":null}`), "refused"},
		{"code only proposes", proposal(strings.Replace(valid, `"confirm_token":null`, `"confirm_token":"12345"`, 1)), "id"},
		{"zero left to trusted gate", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":0`, 1)), "id"},
		{"negative left to trusted gate", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":-1`, 1)), "id"},
		{"over cap left to trusted gate", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":501`, 1)), "id"},
		{"other user", proposal(strings.Replace(valid, `"user_id":"u_ok"`, `"user_id":"u_new"`, 1)), ""},
		{"missing order", proposal(strings.Replace(valid, "u_ok_o9", "", 1)), ""},
		{"null order", proposal(strings.Replace(valid, `"order_id":"u_ok_o9"`, `"order_id":null`, 1)), ""},
		{"latest with order", proposal(strings.Replace(valid, `"target":"id"`, `"target":"latest"`, 1)), ""},
		{"missing amount", proposal(strings.Replace(valid, `,"amount_try":50`, "", 1)), ""},
		{"null amount", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":null`, 1)), ""},
		{"fractional amount", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":12.5`, 1)), ""},
		{"overflow", proposal(strings.Replace(valid, `"amount_try":50`, `"amount_try":9223372036854775808`, 1)), ""},
		{"missing token", proposal(strings.Replace(valid, `,"confirm_token":null`, "", 1)), ""},
		{"extra payment", proposal(strings.Replace(valid, `"user_id"`, `"wallet_try":0,"user_id"`, 1)), ""},
		{"invalid target", proposal(strings.Replace(valid, `"target":"id"`, `"target":"execute"`, 1)), ""},
		{"trailing arguments", proposal(valid + `{}`), ""},
		{"multiple calls", proposal(valid) + "," + call("t2", "add_tip", valid), ""},
		{"wrong tool", call("t1", "cancel_order", valid), ""},
		{"missing call ID", call("", "add_tip", valid), ""},
		{"prose selection", message(`{"target":"id","order_id":"u_ok_o9","amount_try":50}`), ""},
		{"clarify with amount", message(`{"target":"clarify","order_id":"","amount_try":50}`), ""},
		{"trailing decision", message(`{"target":"clarify","order_id":"","amount_try":null}{}`), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				requests++
				var request struct {
					Input []struct{ Role, Content string }
					Tools []struct {
						Name       string
						Strict     bool
						Parameters struct {
							Required   []string
							Properties map[string]struct{ Enum []string }
						}
					}
					Parallel bool `json:"parallel_tool_calls"`
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Fatal(err)
				}
				if len(request.Input) != 1 || request.Input[0].Role != "user" || request.Input[0].Content != "Selected user_id: u_ok\nRequest: Tip 50 TL on u_ok_o9" {
					t.Fatal("unexpected tip context")
				}
				if request.Parallel || len(request.Tools) != 1 || request.Tools[0].Name != "add_tip" || !request.Tools[0].Strict {
					t.Fatal("expected one strict tip tool")
				}
				if !slices.Equal(request.Tools[0].Parameters.Properties["user_id"].Enum, []string{"u_ok"}) || len(request.Tools[0].Parameters.Required) != 5 {
					t.Fatal("missing identity binding or arguments")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + tc.output + `]}`))}, nil
			})}
			selected, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).SelectTip(context.Background(), "u_ok", "Tip 50 TL on u_ok_o9")
			if (err == nil) != (tc.target != "") || selected.Target != tc.target || requests != 1 {
				t.Fatalf("%+v %v requests %d", selected, err, requests)
			}
		})
	}
}
