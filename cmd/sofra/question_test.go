package main

import (
	"bytes"
	"context"
	"flag"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"sofra/internal/ui"
)

func TestQuestionRequiresModelAndNonblankInput(t *testing.T) {
	for _, args := range [][]string{{"-question", "Show my cart"}, {"-llm", "-question", "  "}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			oldArgs, oldFlags := os.Args, flag.CommandLine
			t.Cleanup(func() { os.Args, flag.CommandLine = oldArgs, oldFlags })
			os.Args = append([]string{"sofra"}, args...)
			flag.CommandLine = flag.NewFlagSet("sofra", flag.ContinueOnError)
			if err := run(); err == nil {
				t.Fatal("invalid question configuration accepted")
			}
		})
	}
}

func TestQuestionScopeUI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "test")
	for _, tt := range []struct{ marker, decision, intent string }{
		{"CLARIFY", "clarify", "clarify_request"},
		{"OUT_OF_SCOPE", "refused", "unsupported_request"},
	} {
		t.Run(tt.marker, func(t *testing.T) {
			client := &http.Client{Transport: cartTransport(func(r *http.Request) (*http.Response, error) {
				body := `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"{\"decision\":\"` + tt.marker + `\"}"}]}]}`
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body)), Header: make(http.Header)}, nil
			})}
			response, err := llmResponse(context.Background(), testConfig(t), "u_ok", "Test question", client)
			if err != nil {
				t.Fatal(err)
			}
			if response.Audit.Decision != tt.decision || response.Audit.Intent != tt.intent {
				t.Fatalf("incorrect audit: %+v", response.Audit)
			}
			if _, ok := response.Blocks[0].(ui.Text); !ok {
				t.Fatal("scope response must not contain cart or confirmation")
			}
			encoder, err := ui.NewEncoder("../../schema/ui_spec.schema.json")
			if err != nil {
				t.Fatal(err)
			}
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err != nil {
				t.Fatal(err)
			}
		})
	}
}
