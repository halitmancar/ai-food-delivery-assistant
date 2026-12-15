// Command kb-search prints retrieval candidates for inspection, not assistant UI.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"

	"sofra/internal/config"
	"sofra/internal/knowledge"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	dataDir := flag.String("data", "data", "fixture directory")
	now := flag.String("now", config.DefaultNow, "simulation clock in RFC3339 format")
	question := flag.String("question", "", "knowledge search question")
	limit := flag.Int("limit", 5, "maximum candidate count")
	flag.Parse()
	if strings.TrimSpace(*question) == "" || *limit <= 0 {
		return fmt.Errorf("provide a nonblank -question and positive -limit")
	}
	cfg, err := config.New(*dataDir, *now)
	if err != nil {
		return err
	}
	index, err := knowledge.Load(cfg.DataDir, cfg.Now)
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(index.Search(*question, *limit)); err != nil {
		return fmt.Errorf("encode search results: %w", err)
	}
	return nil
}
