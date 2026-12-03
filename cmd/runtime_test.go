package cmd

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/alecthomas/kong"
)

// The configuration file supplies values that flags and env vars leave unset.
func TestApplyConfigFileFillsUnsetFlags(t *testing.T) {
	cli := &CLI{}
	parser, err := kong.New(cli)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}

	ctx, parseErr := parser.Parse([]string{"session"})
	if parseErr != nil {
		t.Fatalf("parse: %v", parseErr)
	}
	applyConfigFile(ctx, map[string]any{
		"subdomain":   "acme",
		"concurrency": float64(3),
	})

	if cli.Subdomain != "acme" {
		t.Errorf("expected subdomain from the config file, got %q", cli.Subdomain)
	}
	if cli.Concurrency != 3 {
		t.Errorf("expected concurrency from the config file, got %d", cli.Concurrency)
	}
}

// The configuration file overrides a flag's default, so `config set
// concurrency 3` takes effect.
func TestApplyConfigFileOverridesDefaults(t *testing.T) {
	cli := &CLI{}
	parser, err := kong.New(cli)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	ctx, err := parser.Parse([]string{"session"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	applyConfigFile(ctx, map[string]any{"concurrency": float64(3)})

	if cli.Concurrency != 3 {
		t.Errorf("expected the config file to override the default, got %d", cli.Concurrency)
	}
}

// A value the configuration file does not mention keeps its default, so the
// file never resets --concurrency to zero.
func TestApplyConfigFileKeepsUnmentionedDefaults(t *testing.T) {
	cli := &CLI{}
	parser, err := kong.New(cli)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	ctx, err := parser.Parse([]string{"session"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	applyConfigFile(ctx, map[string]any{"subdomain": "acme"})

	if cli.Concurrency != 8 {
		t.Errorf("expected the default concurrency of 8 to survive, got %d", cli.Concurrency)
	}
}

// A command-line flag wins over the configuration file.
func TestApplyConfigFileDoesNotOverrideFlags(t *testing.T) {
	cli := &CLI{}
	parser, err := kong.New(cli)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	ctx, err := parser.Parse([]string{"session", "--subdomain", "flagvalue"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	applyConfigFile(ctx, map[string]any{"subdomain": "filevalue"})

	if cli.Subdomain != "flagvalue" {
		t.Errorf("expected the flag to win, got %q", cli.Subdomain)
	}
}

// An env var wins over the configuration file.
func TestApplyConfigFileDoesNotOverrideEnv(t *testing.T) {
	t.Setenv("FSVC_SUBDOMAIN", "envvalue")
	cli := &CLI{}
	parser, err := kong.New(cli)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	ctx, err := parser.Parse([]string{"session"})
	if err != nil {
		t.Fatalf("parse: %v", err)
	}

	applyConfigFile(ctx, map[string]any{"subdomain": "filevalue"})

	if cli.Subdomain != "envvalue" {
		t.Errorf("expected the env value to win, got %q", cli.Subdomain)
	}
}

// A missing configuration file is reported as such, not as a read failure.
func TestLoadConfigFileMissing(t *testing.T) {
	_, err := loadConfigFile(filepath.Join(t.TempDir(), "absent.json"))
	if err == nil || !errors.Is(err, ErrConfigNotFound) {
		t.Fatalf("expected ErrConfigNotFound, got %v", err)
	}
}

func TestLoadConfigFileReadsFlatAndNested(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fsvc.json")
	if err := os.WriteFile(path, []byte(`{"subdomain":"acme","nested":{"base-url":"http://x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	values, err := loadConfigFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if values["subdomain"] != "acme" || values["nested-base-url"] != "http://x" {
		t.Errorf("unexpected config values: %v", values)
	}
}
