package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/alecthomas/kong"
)

// appName is used for config path resolution. SetAppName overrides it.
var appName = "fsvc"

// tz is set by Execute from the --tz flag before commands run.
var tz string

// concurrency is the maximum number of in-flight requests during the
// concurrent phases (conversation scans, batch updates, media downloads).
// Execute overrides it from --concurrency; tests may set it directly.
var concurrency = 8

// awaitingAgentRegex promotes a ticket into the awaiting-agent list when its
// latest comment matches. Execute sets it from --awaiting-agent-regex; an empty
// pattern leaves the classification to who wrote the last message.
var awaitingAgentRegex string

// now returns the current time; tests may replace it to pin the clock.
var now = time.Now

// nowInTZ returns the current time in the configured timezone (or local if unset).
func nowInTZ() time.Time {
	return NowInTZAt(tz, now())
}

const configFileFlagName = "config-file"

// flagAssignmentParts is the key/value count in --flag=value.
const flagAssignmentParts = 2

// SetAppName sets the binary name used for config path and env lookup.
func SetAppName(name string) {
	if name != "" {
		appName = name
	}
}

// App carries the resolved config file path to commands.
type App struct {
	cfgPath string
}

// CfgPath returns the configuration file path in use.
func (a *App) CfgPath() string {
	if a == nil || a.cfgPath == "" {
		return resolveConfigPath()
	}
	return a.cfgPath
}

func resolveConfigPath() string {
	envKey := strings.ToUpper(appName) + "_CONFIG_FILE"
	if cf := os.Getenv(envKey); cf != "" {
		return cf
	}
	localFile := appName + ".json"
	if _, err := os.Stat(localFile); err == nil {
		return localFile
	}
	if dir, err := os.UserConfigDir(); err == nil {
		return filepath.Join(dir, appName, appName+".json")
	}
	return localFile
}

// Execute parses the command line and runs the selected command.
func Execute(ctx context.Context) {
	app := &App{}
	if cf := resolveConfigFileFlag(); cf != "" {
		app.cfgPath = cf
	}
	activeConfig := app.CfgPath()

	cli := &CLI{}
	client := New(ClientConfig{})
	options := []kong.Option{
		kong.Name(appName),
		kong.Description("Freshservice private-API CLI"),
		kong.UsageOnError(),
		kong.ConfigureHelp(kong.HelpOptions{Compact: true}),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Bind(app),
		kong.Bind(client),
	}

	configValues, err := loadConfigFile(activeConfig)
	if err != nil && !errors.Is(err, ErrConfigNotFound) {
		fmt.Fprintf(os.Stderr, "warning: ignoring config: %v\n", err)
	}

	k, err := kong.New(cli, options...)
	if err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}

	kongCtx, err := k.Parse(os.Args[1:])
	k.FatalIfErrorf(err)
	applyConfigFile(kongCtx, configValues)

	app.cfgPath = cli.ConfigFile
	tz = cli.TimeZone
	concurrency = cli.Concurrency
	awaitingAgentRegex = cli.AwaitingRegex
	client.Update(clientConfigFromCLI(cli))
	k.FatalIfErrorf(kongCtx.Run())
}

func resolveConfigFileFlag() string {
	for i, arg := range os.Args {
		if arg == "--"+configFileFlagName && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
		if strings.HasPrefix(arg, "--"+configFileFlagName+"=") {
			return strings.SplitN(arg, "=", flagAssignmentParts)[1]
		}
	}
	return ""
}

// JSONResolver parses flat or nested JSON configuration into one flat map of
// flag values. Nested objects are flattened with "-" joins, so
// {"nested":{"base-url":"x"}} sets the "nested-base-url" flag.
func JSONResolver(r io.Reader) (map[string]any, error) {
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("read config: %w", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse config: %w", err)
	}
	flat := make(map[string]any)

	var flattenNested func(prefix string, m map[string]any)
	flattenNested = func(prefix string, m map[string]any) {
		for k, v := range m {
			key := k
			if prefix != "" {
				key = prefix + "-" + k
			}
			if sub, ok := v.(map[string]any); ok {
				flattenNested(key, sub)
			} else if prefix != "" {
				flat[key] = v
			}
		}
	}
	flattenNested("", raw)

	for k, v := range raw {
		if _, isMap := v.(map[string]any); !isMap {
			flat[k] = v
		}
	}
	return flat, nil
}

// ErrConfigNotFound reports that no configuration file exists yet.
var ErrConfigNotFound = errors.New("configuration file not found")

// loadConfigFile reads the JSON configuration file at path, reporting
// ErrConfigNotFound when it does not exist so the caller can carry on with
// flags and env vars alone.
func loadConfigFile(path string) (map[string]any, error) {
	data, err := readFileIn(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", path, ErrConfigNotFound)
		}
		return nil, fmt.Errorf("open config: %w", err)
	}
	return JSONResolver(bytes.NewReader(data))
}

// applyConfigFile values every root flag the configuration file mentions,
// unless the command line or an env var already set it. The precedence is
// flag > env > file > default, which is what the README documents.
func applyConfigFile(ctx *kong.Context, values map[string]any) {
	set := map[*kong.Flag]bool{}
	for _, path := range ctx.Path {
		if path.Flag != nil {
			set[path.Flag] = true
		}
	}
	for _, flag := range ctx.Model.Flags {
		raw, ok := values[flag.Name]
		if !ok || set[flag] {
			continue
		}
		if envIsSet(flag) {
			continue
		}
		setFlagFromValue(flag.Target, raw)
	}
}

// envIsSet reports whether any env var bound to flag holds a value.
func envIsSet(flag *kong.Flag) bool {
	for _, env := range flag.Envs {
		if _, present := os.LookupEnv(env); present {
			return true
		}
	}
	return false
}

// setFlagFromValue assigns a decoded JSON value to a flag target.
func setFlagFromValue(target reflect.Value, raw any) {
	switch target.Kind() {
	case reflect.String:
		if text, ok := raw.(string); ok {
			target.SetString(text)
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if number, ok := raw.(float64); ok {
			target.SetInt(int64(number))
		}
	case reflect.Bool:
		if value, ok := raw.(bool); ok {
			target.SetBool(value)
		}
	case reflect.Invalid, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64,
		reflect.Uintptr, reflect.Float32, reflect.Float64, reflect.Complex64, reflect.Complex128,
		reflect.Array, reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer,
		reflect.Slice, reflect.Struct, reflect.UnsafePointer:
		// Command groups and kinds the configuration file never holds.
	}
}
