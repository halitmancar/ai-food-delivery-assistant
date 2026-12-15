package ui

import (
	"bytes"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
)

func TestEncoderRejectsInvalidResponsesBeforeWriting(t *testing.T) {
	encoder, err := NewEncoder(filepath.Join("..", "..", "schema", "ui_spec.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	valid := Response{
		Version: "1", Blocks: []Block{Text{Type: "text", Markdown: "Your cart is empty."}},
		Audit: Audit{UserID: "u_ok", Intent: "view_cart", Decision: "answered"},
	}
	cases := []struct {
		name   string
		change func(*Response)
	}{
		{"wrong version", func(r *Response) { r.Version = "2" }},
		{"missing decision", func(r *Response) { r.Audit.Decision = "" }},
		{"invalid decision", func(r *Response) { r.Audit.Decision = "ok" }},
		{"null blocks", func(r *Response) { r.Blocks = nil }},
		{"empty blocks", func(r *Response) { r.Blocks = []Block{} }},
		{"unknown component", func(r *Response) { r.Blocks = []Block{Text{Type: "html"}} }},
		{"null cart items", func(r *Response) { r.Blocks = []Block{CartSummary{Type: "cart_summary"}} }},
		{"extra field", func(r *Response) { r.Blocks = []Block{extraFieldBlock{Type: "text", Markdown: "Hello", Extra: true}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			response := valid
			tc.change(&response)
			var output bytes.Buffer
			if err := encoder.Encode(&output, response); err == nil {
				t.Fatal("expected schema validation error")
			}
			if output.Len() != 0 {
				t.Fatal("invalid response was written to output")
			}
		})
	}
	var output bytes.Buffer
	if err := encoder.Encode(&output, valid); err != nil {
		t.Fatal(err)
	}
	if err := encoder.Encode(failingWriter{}, valid); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("writer error not preserved: %v", err)
	}
}

// Deliberately invalid component to test additionalProperties in the real schema.
type extraFieldBlock struct {
	Type     string `json:"type"`
	Markdown string `json:"markdown"`
	Extra    bool   `json:"extra"`
}

func (extraFieldBlock) isBlock() {}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

func TestEncoderPreservesZeroAndFalse(t *testing.T) {
	encoder, err := NewEncoder(filepath.Join("..", "..", "schema", "ui_spec.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	response := Response{
		Version: "1", Audit: Audit{Decision: "answered"},
		Blocks: []Block{CartSummary{
			Type: "cart_summary", Items: []CartItem{}, DeliveryFeeTRY: 0, MeetsMinimum: false,
		}},
	}
	var output bytes.Buffer
	if err := encoder.Encode(&output, response); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"delivery_fee_try": 0`, `"meets_minimum": false`, `"items": []`} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("missing %s in %s", expected, output.String())
		}
	}
}
