package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadOpenAI(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "  test-key  ")
	t.Setenv("OPENAI_MODEL", "")
	cfg, err := LoadOpenAI()
	if err != nil || cfg.APIKey != "test-key" || cfg.Model != DefaultOpenAIModel {
		t.Fatal("expected trimmed API key and default model")
	}
	t.Setenv("OPENAI_MODEL", " custom-model ")
	cfg, err = LoadOpenAI()
	if err != nil || cfg.Model != "custom-model" {
		t.Fatal("expected model override")
	}
	t.Setenv("OPENAI_API_KEY", " \n ")
	if _, err := LoadOpenAI(); err == nil {
		t.Fatal("expected error for blank key")
	}
}

func TestOpenAIEnvFile(t *testing.T) {
	for _, name := range []string{"OPENAI_API_KEY", "OPENAI_MODEL"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(t.TempDir(), ".env")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("# Windows file\r\nOPENAI_API_KEY=\"file-key\"\r\nOPENAI_MODEL='file-model'\r\n")
	cfg, err := loadOpenAI(path)
	if err != nil || cfg.APIKey != "file-key" || cfg.Model != "file-model" {
		t.Fatal("file configuration not loaded")
	}
	if _, exists := os.LookupEnv("OPENAI_API_KEY"); exists {
		t.Fatal("loader mutated environment")
	}
	t.Setenv("OPENAI_API_KEY", "environment-key")
	t.Setenv("OPENAI_MODEL", "environment-model")
	cfg, err = loadOpenAI(path)
	if err != nil || cfg.APIKey != "environment-key" || cfg.Model != "environment-model" {
		t.Fatal("environment must take precedence")
	}
	cfg, err = loadOpenAI(filepath.Join(t.TempDir(), "missing"))
	if err != nil || cfg.APIKey != "environment-key" {
		t.Fatal("missing file must be optional")
	}
	t.Setenv("OPENAI_API_KEY", "")
	if _, err := loadOpenAI(path); err == nil {
		t.Fatal("explicit empty environment must not fall back to file")
	}
	write("OPENAI_API_KEY=\"secret-test-value")
	if _, err := loadOpenAI(path); err == nil || strings.Contains(err.Error(), "secret-test-value") {
		t.Fatal("malformed file must fail without exposing contents")
	}
	if _, err := loadOpenAI(t.TempDir()); err == nil {
		t.Fatal("unreadable file must fail")
	}
}
