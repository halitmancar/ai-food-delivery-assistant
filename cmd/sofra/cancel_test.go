package main

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"sofra/internal/tools"
	"sofra/internal/ui"
)

func TestCancellationCLI(t *testing.T) {
	encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	session, err := tools.LoadOrderSession("../../data", "u_ok", func() time.Time { return time.Date(2026, 8, 20, 12, 0, 0, 0, time.UTC) })
	if err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	step := 0
	token := ""
	input := orderInput(func(p []byte) (int, error) {
		step++
		if step == 1 {
			var first struct {
				Blocks []struct {
					Action string
					Token  string `json:"confirm_token"`
				}
			}
			if err := json.Unmarshal(output.Bytes(), &first); err != nil {
				t.Fatal(err)
			}
			if first.Blocks[0].Action != "cancel_order" {
				t.Fatal("wrong action")
			}
			token = first.Blocks[0].Token
		}
		if step <= 2 {
			return copy(p, "confirm "+token+"\n"), nil
		}
		return 0, io.EOF
	})
	if err := runCancellation(session, "u_ok", "u_ok_o9", input, &output, encoder); err != nil {
		t.Fatal(err)
	}
	decoder := json.NewDecoder(bytes.NewReader(output.Bytes()))
	for _, decision := range []string{"needs_confirmation", "answered", "blocked"} {
		var response struct {
			Audit  ui.Audit
			Blocks []map[string]any
		}
		if err := decoder.Decode(&response); err != nil {
			t.Fatal(err)
		}
		if response.Audit.Decision != decision || response.Audit.Intent != "cancel_order" {
			t.Fatal(response.Audit)
		}
		if decision == "answered" && response.Blocks[0]["status"] != "cancelled" {
			t.Fatal("false cancellation success")
		}
	}
	output.Reset()
	if err := runCancellation(session, "u_ok", "u_ok_o1", strings.NewReader("confirm anything\n"), &output, encoder); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output.String(), "confirm_token") || !strings.Contains(output.String(), "not_cancellable") {
		t.Fatal("delivered order prompted confirmation")
	}
}
