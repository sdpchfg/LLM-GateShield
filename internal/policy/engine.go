package policy

import (
	"regexp"
	"strings"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

type Stage string

const (
	StageInput  Stage = "input"
	StageOutput Stage = "output"
)

type Match struct {
	PolicyName string
	Action     string
	RuleNames  []string
	Message    string
}

type Context struct {
	ClientID string
	Model    string
}

type Engine struct {
	input  []compiledPolicy
	output []compiledPolicy
}

type compiledPolicy struct {
	name             string
	action           string
	message          string
	matchMode        string
	appliesToClients map[string]struct{}
	appliesToModels  map[string]struct{}
	rules            []compiledRule
}

type compiledRule struct {
	name     string
	ruleType string
	pattern  string
	lowered  string
	caseSensitive bool
	regex    *regexp.Regexp
}

func New(cfg config.PoliciesConfig) (*Engine, error) {
	input, err := compilePolicies(cfg.Input)
	if err != nil {
		return nil, err
	}
	output, err := compilePolicies(cfg.Output)
	if err != nil {
		return nil, err
	}
	return &Engine{input: input, output: output}, nil
}

func (e *Engine) Evaluate(stage Stage, ctx Context, text string) []Match {
	var policies []compiledPolicy
	if stage == StageInput {
		policies = e.input
	} else {
		policies = e.output
	}

	var matches []Match
	for _, pol := range policies {
		if !pol.applies(ctx) {
			continue
		}
		matchedRules := pol.match(text)
		if len(matchedRules) == 0 {
			continue
		}
		matches = append(matches, Match{
			PolicyName: pol.name,
			Action:     pol.action,
			RuleNames:  matchedRules,
			Message:    pol.message,
		})
	}
	return matches
}

func compilePolicies(configs []config.PolicyConfig) ([]compiledPolicy, error) {
	policies := make([]compiledPolicy, 0, len(configs))
	for _, c := range configs {
		if !c.Enabled {
			continue
		}
		policy := compiledPolicy{
			name:             c.Name,
			action:           c.Action,
			message:          c.Message,
			matchMode:        c.MatchMode,
			appliesToClients: makeSet(c.AppliesToClients),
			appliesToModels:  makeSet(c.AppliesToModels),
			rules:            make([]compiledRule, 0, len(c.Rules)),
		}
		for _, rule := range c.Rules {
			compiled := compiledRule{
				name:          rule.Name,
				ruleType:      rule.Type,
				pattern:       rule.Pattern,
				lowered:       strings.ToLower(rule.Pattern),
				caseSensitive: rule.CaseSensitive,
			}
			if rule.Type == "regex" {
				pattern := rule.Pattern
				if !rule.CaseSensitive {
					pattern = "(?i)" + pattern
				}
				re, err := regexp.Compile(pattern)
				if err != nil {
					return nil, err
				}
				compiled.regex = re
			}
			policy.rules = append(policy.rules, compiled)
		}
		policies = append(policies, policy)
	}
	return policies, nil
}

func (p compiledPolicy) applies(ctx Context) bool {
	if !matchesScope(p.appliesToClients, ctx.ClientID) {
		return false
	}
	if !matchesScope(p.appliesToModels, ctx.Model) {
		return false
	}
	return true
}

func (p compiledPolicy) match(text string) []string {
	if len(p.rules) == 0 {
		return nil
	}

	var matched []string
	for _, rule := range p.rules {
		if rule.matches(text) {
			matched = append(matched, rule.name)
		}
	}

	switch p.matchMode {
	case "all":
		if len(matched) == len(p.rules) {
			return matched
		}
		return nil
	default:
		if len(matched) > 0 {
			return matched
		}
		return nil
	}
}

func (r compiledRule) matches(text string) bool {
	switch r.ruleType {
	case "regex":
		return r.regex != nil && r.regex.MatchString(text)
	default:
		if r.caseSensitive {
			return strings.Contains(text, r.pattern)
		}
		return strings.Contains(strings.ToLower(text), r.lowered)
	}
}

func makeSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			set[value] = struct{}{}
		}
	}
	return set
}

func matchesScope(set map[string]struct{}, value string) bool {
	if len(set) == 0 {
		return true
	}
	if _, ok := set["*"]; ok {
		return true
	}
	_, ok := set[value]
	return ok
}
