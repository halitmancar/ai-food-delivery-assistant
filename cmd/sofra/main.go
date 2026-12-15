// Command sofra starts the Sofra CLI.
package main

import (
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"sofra/internal/config"
	"sofra/internal/ui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run returns errors to main, which owns reporting and the process exit code.
func run() error {
	dataDir := flag.String("data", "data", "directory containing the supplied JSON fixtures")
	now := flag.String("now", config.DefaultNow, "simulation clock in RFC3339 format")
	userID := flag.String("user", "u_ok", "user ID to look up in the mock dataset")
	schemaPath := flag.String("schema", "schema/ui_spec.schema.json", "UI JSON schema path")
	useLLM := flag.Bool("llm", false, "ask questions or prepare orders, cancellations and tips through OpenAI (paid)")
	question := flag.String("question", "What is in my cart?", "question for -llm, in English or Turkish")
	orderExistingCart := flag.Bool("order-cart", false, "interactively confirm and place the existing cart in temporary mock state")
	chatMode := flag.Bool("chat", false, "keep shared mock state across questions; requires -llm")
	flag.Parse()
	if flag.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments; separate flags from quoted values with a space")
	}
	questionSet := false
	flag.Visit(func(f *flag.Flag) {
		if f.Name == "question" {
			questionSet = true
		}
	})
	if *chatMode && (!*useLLM || *orderExistingCart) {
		return fmt.Errorf("-chat requires -llm and cannot be combined with -order-cart")
	}
	if *orderExistingCart && (*useLLM || questionSet) {
		return fmt.Errorf("-order-cart cannot be combined with -llm or -question")
	}
	if questionSet && !*useLLM {
		return fmt.Errorf("-question requires -llm")
	}
	if *useLLM && strings.TrimSpace(*question) == "" {
		return fmt.Errorf("question must not be empty")
	}

	cfg, err := config.New(*dataDir, *now)
	if err != nil {
		return fmt.Errorf("configuration error: %w", err)
	}

	encoder, err := ui.NewEncoder(*schemaPath)
	if err != nil {
		return err
	}
	if *orderExistingCart {
		return orderCart(cfg, *userID, os.Stdin, os.Stdout, encoder)
	}
	if *chatMode {
		initial := ""
		if questionSet {
			initial = *question
		}
		return runChat(context.Background(), cfg, *userID, initial, &http.Client{Timeout: 60 * time.Second}, os.Stdin, os.Stdout, encoder)
	}
	if *useLLM {
		return runLLMQuestion(context.Background(), cfg, *userID, *question, &http.Client{Timeout: 60 * time.Second}, os.Stdin, os.Stdout, encoder)
	}
	response, cartErr := cartResponse(cfg.DataDir, *userID)
	if err := encoder.Encode(os.Stdout, response); err != nil {
		return err
	}
	return cartErr
}
