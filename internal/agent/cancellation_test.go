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

func TestCancellationSelection(t *testing.T) {
	const valid = `{"user_id":"u_ok","target":"id","order_id":"u_ok_o9","confirm_token":null}`
	proposal := func(args string) string { return call("c1", "cancel_order", args) }
	message := func(text string) string {
		data, err := json.Marshal(map[string]any{"type": "message", "content": []any{map[string]string{"type": "output_text", "text": text}}})
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	for _, tc := range []struct{ name, output, target string }{
		{"explicit ID", proposal(valid), "id"},
		{"latest", proposal(`{"user_id":"u_ok","target":"latest","order_id":"","confirm_token":null}`), "latest"},
		{"clarify", message(`{"target":"clarify","order_id":""}`), "clarify"},
		{"refused", message(`{"target":"refused","order_id":""}`), "refused"},
		{"code only proposes", proposal(strings.Replace(valid, `"confirm_token":null`, `"confirm_token":"12345"`, 1)), "id"},
		{"foreign ID left to trusted ownership check", proposal(strings.Replace(valid, "u_ok_o9", "u_new_o1", 1)), "id"},
		{"wrong user", proposal(strings.Replace(valid, `"user_id":"u_ok"`, `"user_id":"u_new"`, 1)), ""},
		{"missing ID", proposal(strings.Replace(valid, "u_ok_o9", "", 1)), ""},
		{"null ID", proposal(strings.Replace(valid, `"order_id":"u_ok_o9"`, `"order_id":null`, 1)), ""},
		{"latest with ID", proposal(strings.Replace(valid, `"target":"id"`, `"target":"latest"`, 1)), ""},
		{"missing token", proposal(strings.Replace(valid, `,"confirm_token":null`, "", 1)), ""},
		{"wrong token type", proposal(strings.Replace(valid, `"confirm_token":null`, `"confirm_token":12345`, 1)), ""},
		{"extra field", proposal(strings.Replace(valid, `"user_id"`, `"approved":true,"user_id"`, 1)), ""},
		{"unknown target", proposal(strings.Replace(valid, `"target":"id"`, `"target":"execute"`, 1)), ""},
		{"trailing arguments", proposal(valid + `{}`), ""},
		{"multiple calls", proposal(valid) + "," + call("c2", "cancel_order", valid), ""},
		{"wrong tool", call("c1", "add_tip", valid), ""},
		{"missing call ID", call("", "cancel_order", valid), ""},
		{"prose proposal", message(`{"target":"id","order_id":"u_ok_o9"}`), ""},
		{"clarify with ID", message(`{"target":"clarify","order_id":"u_ok_o9"}`), ""},
		{"trailing decision", message(`{"target":"clarify","order_id":""}{}`), ""},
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
				if len(request.Input) != 1 || request.Input[0].Role != "user" || request.Input[0].Content != "Selected user_id: u_ok\nRequest: Cancel my last order" {
					t.Fatal("cancellation context must contain only selected identity and the request")
				}
				if request.Parallel || len(request.Tools) != 1 || request.Tools[0].Name != "cancel_order" || !request.Tools[0].Strict {
					t.Fatal("expected one strict cancellation tool")
				}
				if !slices.Equal(request.Tools[0].Parameters.Properties["user_id"].Enum, []string{"u_ok"}) || len(request.Tools[0].Parameters.Required) != 4 {
					t.Fatal("missing identity binding or arguments")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"status":"completed","output":[` + tc.output + `]}`))}, nil
			})}
			selected, err := NewOpenAI(config.OpenAI{APIKey: "test", Model: "test"}, client).SelectCancellation(context.Background(), "u_ok", "Cancel my last order")
			if (err == nil) != (tc.target != "") || selected.Target != tc.target || requests != 1 {
				t.Fatalf("%+v %v requests %d", selected, err, requests)
			}
		})
	}
}
