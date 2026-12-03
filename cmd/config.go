package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ConfigCmdGroup is the parent command for configuration management.
type ConfigCmdGroup struct {
	Path  ConfigPathCmd  `cmd:"" help:"Show configuration file path"`
	Show  ConfigShowCmd  `cmd:"" help:"Print current configuration values (secrets masked)"`
	Set   ConfigSetCmd   `cmd:"" help:"Set a config value"`
	Unset ConfigUnsetCmd `cmd:"" help:"Unset a config value"`
}

// ErrUnknownConfigKey reports a key the CLI would never read.
var ErrUnknownConfigKey = errors.New("unknown configuration key")

// configClasses is every setting the CLI reads, mapped to whether its value is
// a secret that must not be printed. Registering each setting here is what makes
// 'config set' typo-safe and lets TestConfigClassesMatchCLIFlags fail closed
// when a flag is added without a decision; the secret:"" tags in root.go
// document the two credentials at the point of definition.
var configClasses = map[string]bool{ // key -> secret
	"awaiting-agent-regex": false,
	"base-url":             false,
	"concurrency":          false,
	"csrf-token":           true,
	"itildesk-session":     true,
	"subdomain":            false,
	"time-zone":            false,
}

// ConfigPathCmd prints the resolved configuration file path.
type ConfigPathCmd struct{}

// Run prints the configuration path and whether the file exists.
func (cmd *ConfigPathCmd) Run(app *App) error {
	p := app.CfgPath()
	if _, err := os.Stat(p); os.IsNotExist(err) {
		fmt.Printf("%s (does not exist)\n", p)
		return nil
	}
	fmt.Println(p)
	return nil
}

// readConfigFile reads the configuration file at path. The directory is
// opened first and the file read relative to it, so the whole path is
// resolved once rather than followed through whatever it points at.
func readConfigFile(path string) ([]byte, error) {
	data, err := readFileIn(filepath.Dir(path), filepath.Base(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("%s: %w", path, fs.ErrNotExist)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read configuration file: %w", err)
	}
	return data, nil
}

// readFileIn reads name from dir, which must exist.
func readFileIn(dir, name string) ([]byte, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", dir, err)
	}
	data, readErr := root.ReadFile(name)
	closeErr := root.Close()
	if readErr != nil {
		return nil, fmt.Errorf("read %s: %w", name, readErr)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close %s: %w", dir, closeErr)
	}
	return data, nil
}

// ConfigShowCmd prints the configuration with secret values masked.
type ConfigShowCmd struct{}

// Run prints the masked configuration, or a note when the file is absent.
func (cmd *ConfigShowCmd) Run(app *App) error {
	p := app.CfgPath()
	data, err := readConfigFile(p)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			fmt.Printf("%s (does not exist)\n", p)
			return nil
		}
		return err
	}

	var cfg map[string]any
	if err := json.Unmarshal(data, &cfg); err != nil {
		// The file is deliberately not echoed: an unparseable config may hold a
		// secret the masker never gets a chance to see.
		return fmt.Errorf("failed to parse configuration file: %w", err)
	}

	// SetEscapeHTML(false): the marker is <set>, not \u003cset\u003e.
	var shown bytes.Buffer
	enc := json.NewEncoder(&shown)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(maskSecrets(cfg)); err != nil {
		return fmt.Errorf("failed to render configuration: %w", err)
	}
	fmt.Print(shown.String())
	return nil
}

// maskSecrets replaces the value of every secret key with a marker.
func maskSecrets(cfg map[string]any) map[string]any {
	masked := maps.Clone(cfg)
	for key, secret := range configClasses {
		if !secret {
			continue
		}
		value, ok := masked[key]
		if !ok {
			continue
		}
		if s, isString := value.(string); isString && s == "" {
			masked[key] = "<empty>"
			continue
		}
		masked[key] = "<set>"
	}
	return masked
}

// isSecretConfigKey reports whether a key's value must not be echoed.
func isSecretConfigKey(key string) bool {
	return configClasses[key]
}

// ConfigSetCmd writes one configuration key.
type ConfigSetCmd struct {
	Key   string `arg:"" help:"Configuration key"`
	Value string `arg:"" help:"Value to set (use '--' before a value that starts with a dash)"`
}

// Run validates the key, stores the coerced value, and echoes it unless it is
// a secret.
func (cmd *ConfigSetCmd) Run(app *App) error {
	if err := validateConfigKey(cmd.Key); err != nil {
		return err
	}

	p := app.CfgPath()
	cfgMap, err := loadConfigMap(p)
	if err != nil {
		return err
	}

	val := parseConfigValue(cmd.Value)
	cfgMap[cmd.Key] = val

	if err := saveConfigMap(p, cfgMap); err != nil {
		return err
	}

	if isSecretConfigKey(cmd.Key) && val != nil {
		fmt.Printf("Set %q = <set>\n", cmd.Key)
		return nil
	}
	fmt.Printf("Set %q = %v\n", cmd.Key, val)
	return nil
}

// ConfigUnsetCmd removes one configuration key.
type ConfigUnsetCmd struct {
	Key string `arg:"" help:"Configuration key to unset"`
}

// Run deletes the key and reports whether it was present.
func (cmd *ConfigUnsetCmd) Run(app *App) error {
	if err := validateConfigKey(cmd.Key); err != nil {
		return err
	}

	p := app.CfgPath()
	cfgMap, err := loadConfigMap(p)
	if err != nil {
		return err
	}

	if _, ok := cfgMap[cmd.Key]; !ok {
		fmt.Printf("Key %q not found\n", cmd.Key)
		return nil
	}
	delete(cfgMap, cmd.Key)

	if err := saveConfigMap(p, cfgMap); err != nil {
		return err
	}
	fmt.Printf("Unset %q\n", cmd.Key)
	return nil
}

// validateConfigKey rejects keys the CLI would never read, so that a typo fails
// loudly instead of silently leaving the CLI unauthenticated.
func validateConfigKey(key string) error {
	if _, known := configClasses[key]; known {
		return nil
	}
	known := make([]string, 0, len(configClasses))
	for k := range configClasses {
		known = append(known, k)
	}
	sort.Strings(known)
	return fmt.Errorf("%w %q; valid keys: %s", ErrUnknownConfigKey, key, strings.Join(known, ", "))
}

// configDirPerm and configFilePerm keep the credential file private.
const (
	configDirPerm  = 0o700
	configFilePerm = 0o600
)

// parseConfigValue coerces a command-line string to the closest JSON type.
func parseConfigValue(raw string) any {
	switch raw {
	case "true":
		return true
	case "false":
		return false
	case "null":
		return nil
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n
	}
	if n, err := strconv.ParseFloat(raw, 64); err == nil {
		return n
	}
	return raw
}

func loadConfigMap(path string) (map[string]any, error) {
	data, err := readConfigFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return make(map[string]any), nil
		}
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("failed to parse configuration file: %w", err)
	}
	if m == nil {
		m = make(map[string]any)
	}
	return m, nil
}

func saveConfigMap(path string, m map[string]any) error {
	// The file holds a session cookie, so it is created readable only by its
	// owner. Existing files keep whatever mode they already have.
	if err := os.MkdirAll(filepath.Dir(path), configDirPerm); err != nil {
		return fmt.Errorf("failed to create config directory: %w", err)
	}
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}
	if err := os.WriteFile(path, append(data, '\n'), configFilePerm); err != nil {
		return fmt.Errorf("failed to write configuration file: %w", err)
	}
	// Tighten a file that predates the 0600 default; never widen one that is
	// already tighter. The write itself succeeded, so a chmod failure is
	// reported without pretending the save did not happen.
	if err := os.Chmod(path, configFilePerm); err != nil {
		return fmt.Errorf("config saved, but tightening permissions failed: %w", err)
	}
	return nil
}
