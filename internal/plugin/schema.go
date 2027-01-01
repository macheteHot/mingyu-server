package plugin

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/macheteHot/mingyu-server/internal/auth"
)

// Config field types supported by config_schema.
const (
	ConfigTypeText     = "text"
	ConfigTypeTextarea = "textarea"
	ConfigTypePassword = "password"
	ConfigTypeNumber   = "number"
	ConfigTypeSelect   = "select"
	ConfigTypeBoolean  = "boolean"
)

const encryptedConfigPrefix = "enc:v1:"

// ConfigField describes one top-level plugin configuration field rendered by
// the core admin UI. Schemas are intentionally flat: nested objects, arrays,
// conditional fields and custom widgets are not part of the protocol.
type ConfigField struct {
	Key         string         `json:"key"`
	Label       string         `json:"label"`
	Type        string         `json:"type"`
	Required    bool           `json:"required,omitempty"`
	Default     any            `json:"default,omitempty"`
	Options     []ConfigOption `json:"options,omitempty"`
	Min         *float64       `json:"min,omitempty"`
	Max         *float64       `json:"max,omitempty"`
	Placeholder string         `json:"placeholder,omitempty"`
	Help        string         `json:"help,omitempty"`
}

// ConfigOption is one selectable value for a select field.
type ConfigOption struct {
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
}

// HasConfigSchema reports whether the plugin asks the core to own and inject
// its configuration.
func (m Manifest) HasConfigSchema() bool { return len(m.ConfigSchema) > 0 }

func validateConfigSchema(schema []ConfigField) error {
	seen := map[string]bool{}
	for i, f := range schema {
		key := strings.TrimSpace(f.Key)
		if key == "" {
			return fmt.Errorf("plugin config_schema field %d missing key", i)
		}
		if !validConfigKey(key) {
			return fmt.Errorf("plugin config_schema key %q must match [a-z0-9_]+", f.Key)
		}
		if seen[key] {
			return fmt.Errorf("plugin config_schema duplicate key %q", key)
		}
		seen[key] = true
		if strings.TrimSpace(f.Label) == "" {
			return fmt.Errorf("plugin config_schema field %q missing label", key)
		}
		switch f.Type {
		case ConfigTypeText, ConfigTypeTextarea, ConfigTypePassword, ConfigTypeNumber, ConfigTypeSelect, ConfigTypeBoolean:
		default:
			return fmt.Errorf("plugin config_schema field %q has unsupported type %q", key, f.Type)
		}
		if f.Type == ConfigTypeSelect {
			if len(f.Options) == 0 {
				return fmt.Errorf("plugin config_schema select field %q requires options", key)
			}
			opts := map[string]bool{}
			for _, opt := range f.Options {
				if strings.TrimSpace(opt.Value) == "" {
					return fmt.Errorf("plugin config_schema select field %q has an empty option value", key)
				}
				if opts[opt.Value] {
					return fmt.Errorf("plugin config_schema select field %q has duplicate option %q", key, opt.Value)
				}
				opts[opt.Value] = true
			}
		}
		if f.Type == ConfigTypeNumber && f.Min != nil && f.Max != nil && *f.Min > *f.Max {
			return fmt.Errorf("plugin config_schema field %q has min > max", key)
		}
		if f.Default != nil {
			if _, err := normalizeFieldValue(f, f.Default); err != nil {
				return fmt.Errorf("plugin config_schema field %q has invalid default: %w", key, err)
			}
		}
	}
	return nil
}

func validConfigKey(key string) bool {
	for _, r := range key {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

func configFieldName(f ConfigField) string {
	if label := strings.TrimSpace(f.Label); label != "" {
		return label
	}
	return f.Key
}

func configValueEmpty(v any) bool {
	if v == nil {
		return true
	}
	if s, ok := v.(string); ok {
		return strings.TrimSpace(s) == ""
	}
	return false
}

func normalizeFieldValue(f ConfigField, raw any) (any, error) {
	switch f.Type {
	case ConfigTypeText, ConfigTypeTextarea, ConfigTypePassword:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("must be a string")
		}
		return s, nil
	case ConfigTypeNumber:
		n, err := toFloat(raw)
		if err != nil {
			return nil, err
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, fmt.Errorf("must be a finite number")
		}
		if f.Min != nil && n < *f.Min {
			return nil, fmt.Errorf("must be >= %v", *f.Min)
		}
		if f.Max != nil && n > *f.Max {
			return nil, fmt.Errorf("must be <= %v", *f.Max)
		}
		return n, nil
	case ConfigTypeBoolean:
		b, ok := raw.(bool)
		if !ok {
			return nil, fmt.Errorf("must be a boolean")
		}
		return b, nil
	case ConfigTypeSelect:
		s, ok := raw.(string)
		if !ok {
			return nil, fmt.Errorf("must be a string")
		}
		for _, opt := range f.Options {
			if opt.Value == s {
				return s, nil
			}
		}
		return nil, fmt.Errorf("must be one of the declared options")
	default:
		return nil, fmt.Errorf("unsupported field type %q", f.Type)
	}
}

func toFloat(raw any) (float64, error) {
	switch v := raw.(type) {
	case float64:
		return v, nil
	case float32:
		return float64(v), nil
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case json.Number:
		return v.Float64()
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		if err != nil {
			return 0, fmt.Errorf("must be a number")
		}
		return f, nil
	default:
		return 0, fmt.Errorf("must be a number")
	}
}

// EffectiveConfig returns the configuration values used at runtime (stored
// values with schema defaults applied) plus the labels of missing required
// fields. Keys not present in the schema are dropped. stored must already be
// decrypted.
func EffectiveConfig(schema []ConfigField, stored map[string]any) (map[string]any, []string) {
	out := map[string]any{}
	var missing []string
	for _, f := range schema {
		raw, ok := stored[f.Key]
		if !ok || configValueEmpty(raw) {
			if f.Default != nil {
				raw, ok = f.Default, true
			} else {
				ok = false
			}
		}
		if ok && !configValueEmpty(raw) {
			if v, err := normalizeFieldValue(f, raw); err == nil {
				out[f.Key] = v
				continue
			}
		}
		if f.Required {
			missing = append(missing, configFieldName(f))
		}
	}
	return out, missing
}

// ApplyConfigInput merges admin form input into the current stored values,
// validates field types and required fields, and returns the normalized values
// to save. An empty or missing password input keeps the existing secret.
func ApplyConfigInput(schema []ConfigField, stored, input map[string]any) (map[string]any, error) {
	out := map[string]any{}
	for _, f := range schema {
		raw, ok := stored[f.Key]
		if !ok || configValueEmpty(raw) {
			continue
		}
		if v, err := normalizeFieldValue(f, raw); err == nil {
			out[f.Key] = v
		}
	}
	for _, f := range schema {
		raw, ok := input[f.Key]
		if !ok {
			continue
		}
		if configValueEmpty(raw) {
			if f.Type == ConfigTypePassword {
				continue
			}
			delete(out, f.Key)
			continue
		}
		v, err := normalizeFieldValue(f, raw)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", configFieldName(f), err)
		}
		out[f.Key] = v
	}
	var missing []string
	for _, f := range schema {
		if _, ok := out[f.Key]; !ok && f.Default != nil && !configValueEmpty(f.Default) {
			if v, err := normalizeFieldValue(f, f.Default); err == nil {
				out[f.Key] = v
			}
		}
		if !f.Required {
			continue
		}
		if v, ok := out[f.Key]; !ok || configValueEmpty(v) {
			missing = append(missing, configFieldName(f))
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("缺少必填配置：%s", strings.Join(missing, "、"))
	}
	return out, nil
}

// EncryptConfig seals password fields at rest. A nil/empty key leaves values
// unchanged so tests and keyless deployments keep working.
func EncryptConfig(schema []ConfigField, values map[string]any, key []byte) (map[string]any, error) {
	out := make(map[string]any, len(values))
	for k, v := range values {
		out[k] = v
	}
	if len(key) == 0 {
		return out, nil
	}
	for _, f := range schema {
		if f.Type != ConfigTypePassword {
			continue
		}
		v, ok := out[f.Key]
		if !ok || configValueEmpty(v) {
			continue
		}
		s, ok := v.(string)
		if !ok {
			return nil, fmt.Errorf("%s: must be a string", configFieldName(f))
		}
		blob, err := auth.Encrypt(key, s)
		if err != nil {
			return nil, err
		}
		out[f.Key] = encryptedConfigPrefix + base64.StdEncoding.EncodeToString(blob)
	}
	return out, nil
}

// DecryptConfig opens password fields previously sealed by EncryptConfig.
// Plaintext values (legacy/test data) pass through unchanged.
func DecryptConfig(schema []ConfigField, stored map[string]any, key []byte) (map[string]any, error) {
	out := make(map[string]any, len(stored))
	for k, v := range stored {
		out[k] = v
	}
	for _, f := range schema {
		if f.Type != ConfigTypePassword {
			continue
		}
		v, ok := out[f.Key]
		if !ok {
			continue
		}
		s, ok := v.(string)
		if !ok || !strings.HasPrefix(s, encryptedConfigPrefix) {
			continue
		}
		if len(key) == 0 {
			return nil, errors.New("plugin config decryption key unavailable")
		}
		blob, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(s, encryptedConfigPrefix))
		if err != nil {
			return nil, fmt.Errorf("decoding plugin config %q: %w", f.Key, err)
		}
		plain, err := auth.Decrypt(key, blob)
		if err != nil {
			return nil, fmt.Errorf("decrypting plugin config %q: %w", f.Key, err)
		}
		out[f.Key] = plain
	}
	return out, nil
}
