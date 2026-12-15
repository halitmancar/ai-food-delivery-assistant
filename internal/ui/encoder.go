package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

// Encoder checks the complete document before writing anything to the output.
type Encoder struct {
	schema *jsonschema.Schema
}

func NewEncoder(schemaPath string) (*Encoder, error) {
	schema, err := jsonschema.Compile(schemaPath)
	if err != nil {
		return nil, fmt.Errorf("compile UI schema: %w", err)
	}
	return &Encoder{schema: schema}, nil
}

func (e *Encoder) Encode(output io.Writer, response Response) error {
	data, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		return fmt.Errorf("encode UI response: %w", err)
	}

	// The validator accepts decoded JSON, not Go structs. UseNumber preserves
	// exact integer amounts instead of converting them to floating-point values.
	var document any
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&document); err != nil {
		return fmt.Errorf("decode UI response for validation: %w", err)
	}
	if err := e.schema.Validate(document); err != nil {
		return fmt.Errorf("validate UI response: %w", err)
	}
	if _, err := output.Write(append(data, '\n')); err != nil {
		return fmt.Errorf("write UI response: %w", err)
	}
	return nil
}
