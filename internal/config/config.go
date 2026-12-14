package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/BurntSushi/toml"
)

// Load reads the mandatory defaults and optional deployment overrides.
// It merges tables by key and replaces scalar and array values.
// The returned unknown keys are for the caller to report at WARN level.
// Semantic validation and automatic resource sizing are separate steps.
func Load(defaultPath, overridePath string) (Config, []string, error) {
	var defaults map[string]any
	if _, err := toml.DecodeFile(defaultPath, &defaults); err != nil {
		return Config{}, nil, configurationError("load default configuration", err)
	}

	var overrides map[string]any
	if _, err := toml.DecodeFile(overridePath, &overrides); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return Config{}, nil, configurationError("load configuration overrides", err)
		}
	}
	mergeTables(defaults, overrides)

	// Merge before decoding into structs: the TOML decoder replaces map
	// entries rather than recursively merging existing domain/account tables.
	var merged bytes.Buffer
	if err := toml.NewEncoder(&merged).Encode(defaults); err != nil {
		return Config{}, nil, fmt.Errorf("encode merged configuration: %w", err)
	}
	var cfg Config
	metadata, err := toml.NewDecoder(&merged).Decode(&cfg)
	if err != nil {
		return Config{}, nil, configurationError("decode effective configuration", err)
	}
	unknown := make([]string, 0)
	for _, key := range metadata.Undecoded() {
		unknown = append(unknown, key.String())
	}
	sort.Strings(unknown)
	return cfg, unknown, nil
}

func mergeTables(base, overrides map[string]any) {
	for key, value := range overrides {
		baseTable, baseOK := base[key].(map[string]any)
		overrideTable, overrideOK := value.(map[string]any)
		if baseOK && overrideOK {
			mergeTables(baseTable, overrideTable)
			continue
		}
		base[key] = value
	}
}

// TOML parse errors can contain the literal that failed to parse. Preserve
// the key and location without exposing the original value or source line.
// Ordinary decoder type errors contain the key and types, not raw values.
func configurationError(stage string, err error) error {
	var parseError toml.ParseError
	if errors.As(err, &parseError) {
		if parseError.LastKey != "" {
			return fmt.Errorf("%s: invalid TOML syntax or value at line %d (key %q)", stage, parseError.Position.Line, parseError.LastKey)
		}
		return fmt.Errorf("%s: invalid TOML syntax or value at line %d", stage, parseError.Position.Line)
	}
	return fmt.Errorf("%s: %w", stage, err)
}
