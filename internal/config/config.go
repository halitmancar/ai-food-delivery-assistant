// Package config holds application settings shared by the other packages.
package config

import (
	"fmt"
	"strings"
	"time"
)

// DefaultNow fixes the simulation date rather than using the computer's clock.
// Noon in Istanbul is our documented default.
const DefaultNow = "2026-08-20T12:00:00+03:00"

// Config is passed to application components instead of using global settings.
type Config struct {
	DataDir string
	Now     time.Time
}

// New validates settings and converts the clock string to a Go time value.
func New(dataDir, now string) (Config, error) {
	if strings.TrimSpace(dataDir) == "" {
		return Config{}, fmt.Errorf("data directory must not be empty")
	}

	parsedNow, err := time.Parse(time.RFC3339, now)
	if err != nil {
		return Config{}, fmt.Errorf("parse simulation clock: %w", err)
	}

	return Config{DataDir: dataDir, Now: parsedNow}, nil
}
