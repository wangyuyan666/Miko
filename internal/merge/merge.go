package merge

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// MergeYAML deep-merges overrideBytes onto baseBytes.
// Maps are merged recursively; scalars and slices in override replace base.
// Slice keys prefixed with "+" (e.g. "+rules") prepend items to the base slice,
// and slice keys suffixed with "+" (e.g. "fake-ip-filter+") append items to the base slice,
// deduplicating while preserving first-seen order.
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

	var prepends map[string][]any
	var appends map[string][]any

	// Pass 1: apply regular keys and collect +key / key+ slice directives.
	for k, ov := range override {
		if target, items, kind := parseSliceDirective(k, ov); kind != sliceOpNone {
			switch kind {
			case sliceOpPrepend:
				if prepends == nil {
					prepends = make(map[string][]any)
				}
				prepends[target] = items
			case sliceOpAppend:
				if appends == nil {
					appends = make(map[string][]any)
				}
				appends[target] = items
			}
			continue
		}

		if oMap, oOK := ov.(map[string]any); oOK {
			if bv, exists := out[k]; exists {
				if bMap, bOK := bv.(map[string]any); bOK {
					out[k] = deepMerge(bMap, oMap)
					continue
				}
			}
			out[k] = deepMerge(nil, oMap)
			continue
		}
		out[k] = ov
	}

	// Pass 2: apply prepends before appends so [+key, base, key+] order is deterministic.
	for target, items := range prepends {
		existing, _ := out[target].([]any)
		combined := make([]any, 0, len(items)+len(existing))
		combined = append(combined, items...)
		combined = append(combined, existing...)
		out[target] = dedupeSlice(combined)
	}
	for target, items := range appends {
		existing, _ := out[target].([]any)
		combined := make([]any, 0, len(existing)+len(items))
		combined = append(combined, existing...)
		combined = append(combined, items...)
		out[target] = dedupeSlice(combined)
	}

	return out
}

type sliceOp int

const (
	sliceOpNone sliceOp = iota
	sliceOpPrepend
	sliceOpAppend
)

func parseSliceDirective(key string, val any) (string, []any, sliceOp) {
	items, ok := val.([]any)
	if !ok || len(key) <= 1 {
		return "", nil, sliceOpNone
	}
	// Preserve Mihomo wildcard domain keys like "+.ts.net" in nameserver-policy.
	if strings.HasPrefix(key, "+.") {
		return "", nil, sliceOpNone
	}
	hasPrefix := strings.HasPrefix(key, "+")
	hasSuffix := strings.HasSuffix(key, "+")
	if hasPrefix && !hasSuffix {
		return key[1:], items, sliceOpPrepend
	}
	if hasSuffix && !hasPrefix {
		return key[:len(key)-1], items, sliceOpAppend
	}
	return "", nil, sliceOpNone
}

func dedupeSlice(items []any) []any {
	out := make([]any, 0, len(items))
	seenComparable := make(map[any]struct{}, len(items))
	var seenOther []any

	for _, item := range items {
		if item == nil || reflect.TypeOf(item).Comparable() {
			if _, dup := seenComparable[item]; dup {
				continue
			}
			seenComparable[item] = struct{}{}
			out = append(out, item)
			continue
		}
		dup := false
		for _, prev := range seenOther {
			if reflect.DeepEqual(prev, item) {
				dup = true
				break
			}
		}
		if !dup {
			seenOther = append(seenOther, item)
			out = append(out, item)
		}
	}
	return out
}
