package config

import (
	"strings"
	"testing"
	"time"
)

func TestDefaultsAndValues(t *testing.T) {
	t.Setenv("GCS_TEST_STR", " value ")
	t.Setenv("GCS_TEST_DUR", "90s")
	t.Setenv("GCS_TEST_INT", "3")
	t.Setenv("GCS_TEST_BOOL", "yes")
	var l Loader
	if got := l.String("GCS_TEST_STR", "x"); got != "value" {
		t.Errorf("String = %q", got)
	}
	if got := l.String("GCS_TEST_UNSET", "def"); got != "def" {
		t.Errorf("String default = %q", got)
	}
	if got := l.Duration("GCS_TEST_DUR", time.Second); got != 90*time.Second {
		t.Errorf("Duration = %v", got)
	}
	if got := l.Int("GCS_TEST_INT", 1); got != 3 {
		t.Errorf("Int = %d", got)
	}
	if got := l.Bool("GCS_TEST_BOOL", false); !got {
		t.Errorf("Bool = %v", got)
	}
	if err := l.Err(); err != nil {
		t.Fatalf("Err = %v", err)
	}
}

func TestCollectsAllErrors(t *testing.T) {
	t.Setenv("GCS_TEST_DUR", "soon")
	t.Setenv("GCS_TEST_INT", "-1")
	var l Loader
	l.Required("GCS_TEST_MISSING")
	l.Duration("GCS_TEST_DUR", time.Second)
	l.Int("GCS_TEST_INT", 1)
	err := l.Err()
	if err == nil {
		t.Fatal("expected an error")
	}
	for _, want := range []string{"GCS_TEST_MISSING is required", "GCS_TEST_DUR", "GCS_TEST_INT"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}
