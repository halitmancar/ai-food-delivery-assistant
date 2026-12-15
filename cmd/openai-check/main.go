// Command openai-check checks API access and one read-tool selection.
// It is a developer diagnostic, not Sofra's final assistant interface.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"sofra/internal/agent"
	"sofra/internal/config"
)

func main() {
	client := &http.Client{Timeout: 60 * time.Second}
	if err := run(context.Background(), client); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("OpenAI check passed: get_cart selected for u_ok. No tool was executed.")
}

func run(ctx context.Context, client *http.Client) error {
	cfg, err := config.LoadOpenAI()
	if err != nil {
		return err
	}
	// This bounded request checks protocol compatibility, not the full tool loop.
	payload := map[string]any{
		"model":               cfg.Model,
		"instructions":        "The authenticated user is u_ok. Use get_cart to read their cart. Do not invent cart data.",
		"input":               "What is in my cart?",
		"store":               false,
		"max_output_tokens":   1024,
		"reasoning":           map[string]string{"effort": "low"},
		"parallel_tool_calls": false,
		"tools": json.RawMessage(`[{
			"type": "function",
			"name": "get_cart",
			"description": "Read the current cart for a user.",
			"strict": true,
			"parameters": {
				"type": "object",
				"properties": {"user_id": {"type": "string"}},
				"required": ["user_id"],
				"additionalProperties": false
			}
		}]`),
	}
	result, err := agent.NewOpenAI(cfg, client).Respond(ctx, payload)
	if err != nil {
		return err
	}
	toolCalls, err := result.FunctionCalls()
	if err != nil {
		return err
	}
	if len(toolCalls) != 1 {
		return fmt.Errorf("expected one get_cart call, received %d tool calls", len(toolCalls))
	}
	item := toolCalls[0]
	var arguments map[string]string
	if err := json.Unmarshal([]byte(item.Arguments), &arguments); err != nil {
		return fmt.Errorf("decode get_cart arguments: %w", err)
	}
	if item.Name != "get_cart" || len(arguments) != 1 || arguments["user_id"] != "u_ok" {
		return fmt.Errorf("OpenAI selected an unexpected tool or arguments")
	}
	return nil
}
