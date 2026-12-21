package manager

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// LocalRulesInfo contains the current machine-local +rules list, notes, and available policy targets.
type LocalRulesInfo struct {
	Rules    []string          `json:"rules"`
	Notes    map[string]string `json:"notes"`
	Policies []string          `json:"policies"`
}

// RuleCondition represents a single sub-condition in a logical AND/OR/NOT rule.
type RuleCondition struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

// AddLocalRuleInput describes a new machine-local rule to prepend to +rules in override.yaml.
type AddLocalRuleInput struct {
	Type       string          `json:"type"`       // DOMAIN-SUFFIX, DOMAIN, DOMAIN-KEYWORD, IP-CIDR, IP-CIDR6, PROCESS-NAME, DST-PORT, AND, OR, NOT, RAW
	Value      string          `json:"value"`      // match value (or full rule when Type == "RAW")
	Policy     string          `json:"policy"`     // DIRECT, REJECT, SELECT, etc.
	NoResolve  bool            `json:"no_resolve"` // optional for IP-CIDR / IP-CIDR6
	Conditions []RuleCondition `json:"conditions"` // sub-conditions for AND / OR / NOT
	Rule       string          `json:"rule"`       // optional pre-formatted rule string
	Note       string          `json:"note"`       // optional human-readable comment/remark
}

// LocalRulesResult returns updated local rules, notes, and optional apply result.
type LocalRulesResult struct {
	Rules   []string          `json:"rules"`
	Notes   map[string]string `json:"notes"`
	Rule    string            `json:"rule,omitempty"`
	Applied *ApplyResult      `json:"applied,omitempty"`
}

// GetLocalRules returns the current +rules list from override.yaml, rule notes, and live policy group targets.
func (m *Manager) GetLocalRules(ctx context.Context) (LocalRulesInfo, error) {
	m.mu.Lock()
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		m.mu.Unlock()
		return LocalRulesInfo{}, err
	}
	overrideRaw, err := m.Store.ReadOverride()
	if err != nil {
		m.mu.Unlock()
		return LocalRulesInfo{}, err
	}
	st, err := m.Store.LoadState()
	m.mu.Unlock()
	if err != nil {
		return LocalRulesInfo{}, err
	}

	rules := []string{}
	if len(strings.TrimSpace(string(overrideRaw))) > 0 {
		var doc map[string]any
		if err := yaml.Unmarshal(overrideRaw, &doc); err == nil && doc != nil {
			if parsed := toStringSlice(doc["+rules"]); len(parsed) > 0 {
				rules = parsed
			}
		}
	}

	notes := buildRuleNotesMap(rules, st.RuleNotes)

	policies := []string{"DIRECT", "REJECT"}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if groups, err := m.Mihomo.GetPolicyGroups(pctx, cfg.APIURL, cfg.Secret); err == nil && len(groups) > 0 {
		sort.Strings(groups)
		seen := map[string]struct{}{"DIRECT": {}, "REJECT": {}}
		for _, g := range groups {
			if _, dup := seen[g]; !dup {
				seen[g] = struct{}{}
				policies = append(policies, g)
			}
		}
	} else {
		policies = append(policies, "SELECT")
	}

	return LocalRulesInfo{
		Rules:    rules,
		Notes:    notes,
		Policies: policies,
	}, nil
}

// AddLocalRule builds and adds a rule to +rules in override.yaml, saves its note, then applies & hot-reloads.
func (m *Manager) AddLocalRule(ctx context.Context, in AddLocalRuleInput) (LocalRulesResult, error) {
	rule, err := formatLocalRule(in)
	if err != nil {
		return LocalRulesResult{}, err
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prevRaw, err := m.Store.ReadOverride()
	if err != nil {
		return LocalRulesResult{}, err
	}
	doc := map[string]any{}
	if len(strings.TrimSpace(string(prevRaw))) > 0 {
		if err := yaml.Unmarshal(prevRaw, &doc); err != nil {
			return LocalRulesResult{}, fmt.Errorf("parse override.yaml: %w", err)
		}
		if doc == nil {
			doc = map[string]any{}
		}
	}

	cur := toStringSlice(doc["+rules"])
	for _, existing := range cur {
		if existing == rule {
			return LocalRulesResult{}, fmt.Errorf("rule %q already exists", rule)
		}
	}
	// Prepend newly added rule so it has highest priority among local rules.
	updatedRules := append([]string{rule}, cur...)
	doc["+rules"] = updatedRules

	encoded, err := encodeOverrideDoc(doc)
	if err != nil {
		return LocalRulesResult{}, err
	}
	if err := m.Store.WriteOverride(encoded); err != nil {
		return LocalRulesResult{}, err
	}

	applied, err := m.applyIfActiveLocked(ctx)
	if err != nil {
		// Roll back override.yaml so a bad rule never leaves override.yaml broken.
		_ = m.Store.WriteOverride(prevRaw)
		return LocalRulesResult{}, err
	}

	st, _ := m.Store.LoadState()
	note := strings.TrimSpace(in.Note)
	if note != "" {
		if st.RuleNotes == nil {
			st.RuleNotes = map[string]string{}
		}
		st.RuleNotes[rule] = note
		_ = m.Store.SaveState(st)
	}

	return LocalRulesResult{
		Rules:   updatedRules,
		Notes:   buildRuleNotesMap(updatedRules, st.RuleNotes),
		Rule:    rule,
		Applied: applied,
	}, nil
}

// DeleteLocalRule removes a rule from +rules in override.yaml, cleans its note, and applies & hot-reloads.
func (m *Manager) DeleteLocalRule(ctx context.Context, rule string) (LocalRulesResult, error) {
	rule = strings.TrimSpace(rule)
	if rule == "" {
		return LocalRulesResult{}, fmt.Errorf("rule is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	prevRaw, err := m.Store.ReadOverride()
	if err != nil {
		return LocalRulesResult{}, err
	}
	doc := map[string]any{}
	if len(strings.TrimSpace(string(prevRaw))) > 0 {
		if err := yaml.Unmarshal(prevRaw, &doc); err != nil {
			return LocalRulesResult{}, fmt.Errorf("parse override.yaml: %w", err)
		}
	}
	if doc == nil {
		return LocalRulesResult{}, fmt.Errorf("rule %q not found", rule)
	}

	cur := toStringSlice(doc["+rules"])
	next := make([]string, 0, len(cur))
	found := false
	for _, r := range cur {
		if r == rule && !found {
			found = true
			continue
		}
		next = append(next, r)
	}
	if !found {
		return LocalRulesResult{}, fmt.Errorf("rule %q not found", rule)
	}

	if len(next) > 0 {
		doc["+rules"] = next
	} else {
		delete(doc, "+rules")
	}

	var encoded []byte
	if len(doc) > 0 {
		encoded, err = encodeOverrideDoc(doc)
		if err != nil {
			return LocalRulesResult{}, err
		}
	}
	if err := m.Store.WriteOverride(encoded); err != nil {
		return LocalRulesResult{}, err
	}

	applied, err := m.applyIfActiveLocked(ctx)
	if err != nil {
		_ = m.Store.WriteOverride(prevRaw)
		return LocalRulesResult{}, err
	}

	st, _ := m.Store.LoadState()
	if st.RuleNotes != nil {
		if _, exists := st.RuleNotes[rule]; exists {
			delete(st.RuleNotes, rule)
			_ = m.Store.SaveState(st)
		}
	}

	return LocalRulesResult{
		Rules:   next,
		Notes:   buildRuleNotesMap(next, st.RuleNotes),
		Rule:    rule,
		Applied: applied,
	}, nil
}

func buildRuleNotesMap(rules []string, stored map[string]string) map[string]string {
	out := make(map[string]string, len(rules))
	tsSet := make(map[string]struct{})
	for _, r := range allTailscaleRules() {
		tsSet[r] = struct{}{}
	}
	for _, r := range rules {
		if stored != nil && strings.TrimSpace(stored[r]) != "" {
			out[r] = stored[r]
			continue
		}
		if _, isTS := tsSet[r]; isTS {
			out[r] = "Tailscale Bypass"
		}
	}
	return out
}

func (m *Manager) applyIfActiveLocked(ctx context.Context) (*ApplyResult, error) {
	cfg, err := m.Store.LoadSettings()
	if err != nil {
		return nil, err
	}
	st, err := m.Store.LoadState()
	if err != nil {
		return nil, err
	}
	if st.ActiveProfile == "" {
		return nil, nil
	}
	res, err := m.applyLocked(ctx, cfg, &st, st.ActiveProfile)
	if err != nil {
		return nil, err
	}
	return &res, nil
}

func encodeOverrideDoc(doc map[string]any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("encode override.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func formatLocalRule(in AddLocalRuleInput) (string, error) {
	if raw := strings.TrimSpace(in.Rule); raw != "" {
		return raw, nil
	}
	rType := strings.ToUpper(strings.TrimSpace(in.Type))
	val := strings.TrimSpace(in.Value)
	policy := strings.TrimSpace(in.Policy)

	if rType == "RAW" {
		if val == "" {
			return "", fmt.Errorf("raw rule cannot be empty")
		}
		return val, nil
	}
	if rType == "" {
		rType = "DOMAIN-SUFFIX"
	}
	if policy == "" {
		return "", fmt.Errorf("target policy cannot be empty")
	}
	if strings.Contains(policy, ",") {
		return "", fmt.Errorf("policy must not contain commas")
	}

	switch rType {
	case "AND", "OR", "NOT":
		if rType == "NOT" && len(in.Conditions) != 1 {
			return "", fmt.Errorf("NOT rule requires exactly 1 condition")
		}
		if (rType == "AND" || rType == "OR") && len(in.Conditions) < 2 {
			return "", fmt.Errorf("%s rule requires at least 2 conditions", rType)
		}
		parts := make([]string, 0, len(in.Conditions))
		for i, c := range in.Conditions {
			ct := strings.ToUpper(strings.TrimSpace(c.Type))
			cv := strings.TrimSpace(c.Value)
			if ct == "" || cv == "" {
				return "", fmt.Errorf("condition #%d type and value cannot be empty", i+1)
			}
			if strings.Contains(cv, ",") || strings.Contains(cv, "(") || strings.Contains(cv, ")") {
				return "", fmt.Errorf("condition #%d value contains invalid characters (use RAW type for nested expressions)", i+1)
			}
			parts = append(parts, fmt.Sprintf("(%s,%s)", ct, cv))
		}
		return fmt.Sprintf("%s,(%s),%s", rType, strings.Join(parts, ","), policy), nil

	case "DOMAIN-SUFFIX", "DOMAIN", "DOMAIN-KEYWORD", "PROCESS-NAME", "DST-PORT":
		if val == "" {
			return "", fmt.Errorf("match value cannot be empty")
		}
		if strings.Contains(val, ",") {
			return "", fmt.Errorf("value must not contain commas (use RAW type for complex rules)")
		}
		return fmt.Sprintf("%s,%s,%s", rType, val, policy), nil

	case "IP-CIDR", "IP-CIDR6":
		if val == "" {
			return "", fmt.Errorf("match value cannot be empty")
		}
		if strings.Contains(val, ",") {
			return "", fmt.Errorf("value must not contain commas")
		}
		if in.NoResolve {
			return fmt.Sprintf("%s,%s,%s,no-resolve", rType, val, policy), nil
		}
		return fmt.Sprintf("%s,%s,%s", rType, val, policy), nil

	default:
		return "", fmt.Errorf("unsupported rule type %q", in.Type)
	}
}
