// Package config reads service configuration from environment variables only (ADR-7 in
// docs/architecture.md). Every variable read here must be declared in .env.example;
// scripts/checks/config_vars.py enforces that.
package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Loader collects configuration errors so a service can report all missing or invalid
// variables at once and fail fast at startup.
type Loader struct {
	errs []string
}

// String returns the value of name, or def when it is unset or empty.
func (l *Loader) String(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

// Required returns the value of name and records an error when it is unset or empty.
func (l *Loader) Required(name string) string {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		l.errs = append(l.errs, name+" is required")
	}
	return v
}

// Secret is Required, for values that must never be logged. It exists so call sites
// document which variables are secrets.
func (l *Loader) Secret(name string) string { return l.Required(name) }

// Duration parses a Go duration (e.g. "60s", "1h").
func (l *Loader) Duration(name string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		l.errs = append(l.errs, fmt.Sprintf("%s=%q is not a positive duration", name, v))
		return def
	}
	return d
}

// Int parses a positive integer.
func (l *Loader) Int(name string, def int) int {
	v := strings.TrimSpace(os.Getenv(name))
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		l.errs = append(l.errs, fmt.Sprintf("%s=%q is not a positive integer", name, v))
		return def
	}
	return n
}

// Bool parses true/false (also 1/0, yes/no).
func (l *Loader) Bool(name string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(name))) {
	case "":
		return def
	case "1", "true", "yes", "on":
		return true
	case "0", "false", "no", "off":
		return false
	default:
		l.errs = append(l.errs, name+" must be true or false")
		return def
	}
}

// Err returns all collected errors, or nil.
func (l *Loader) Err() error {
	if len(l.errs) == 0 {
		return nil
	}
	return fmt.Errorf("invalid configuration: %s", strings.Join(l.errs, "; "))
}
