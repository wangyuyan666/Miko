package merge

import (
	"bytes"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// MergeYAML deep-merges overrideBytes onto baseBytes.
// Maps are merged recursively; scalars and slices in override replace base.
// If overrideBytes has no keys (empty or comments only), baseBytes is returned as-is
// after verifying it parses as a valid YAML mapping.
func MergeYAML(baseBytes, overrideBytes []byte) ([]byte, error) {
	var base map[string]any
	if err := yaml.Unmarshal(baseBytes, &base); err != nil {
		return nil, fmt.Errorf("parse base yaml: %w", err)
	}
	if base == nil {
		return nil, fmt.Errorf("base yaml is empty or not a mapping")
	}

	if len(strings.TrimSpace(string(overrideBytes))) == 0 {
		return baseBytes, nil
	}

	var override map[string]any
	if err := yaml.Unmarshal(overrideBytes, &override); err != nil {
		return nil, fmt.Errorf("parse override yaml: %w", err)
	}
	if len(override) == 0 {
		return baseBytes, nil
	}

	merged := deepMerge(base, override)

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(merged); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode merged yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// ValidateYAMLSyntax checks that raw bytes parse as a YAML mapping (or empty when allowEmpty is true).
func ValidateYAMLSyntax(raw []byte, allowEmpty bool) error {
	if len(strings.TrimSpace(string(raw))) == 0 {
		if allowEmpty {
			return nil
		}
		return fmt.Errorf("yaml content is empty")
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("invalid yaml: %w", err)
	}
	if !allowEmpty && len(doc) == 0 {
		return fmt.Errorf("yaml must contain at least one key")
	}
	return nil
}

// EnsureDefaults fills missing (or empty-string) top-level keys without overwriting existing values.
func EnsureDefaults(raw []byte, defaults map[string]any) ([]byte, error) {
	if len(defaults) == 0 {
		return raw, nil
	}
	var doc map[string]any
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("parse yaml for defaults: %w", err)
	}
	if doc == nil {
		return raw, nil
	}

	changed := false
	for k, v := range defaults {
		existing, ok := doc[k]
		if !ok || existing == nil {
			doc[k] = v
			changed = true
			continue
		}
		if s, isStr := existing.(string); isStr && strings.TrimSpace(s) == "" {
			doc[k] = v
			changed = true
		}
	}
	if !changed {
		return raw, nil
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode yaml with defaults: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func deepMerge(base, override map[string]any) map[string]any {
	out := make(map[string]any, len(base)+len(override))
	for k, v := range base {
		out[k] = v
	}
	for k, ov := range override {
		if bv, exists := out[k]; exists {
			bMap, bOK := bv.(map[string]any)
			oMap, oOK := ov.(map[string]any)
			if bOK && oOK {
				out[k] = deepMerge(bMap, oMap)
				continue
			}
		}
		out[k] = ov
	}
	return out
}
