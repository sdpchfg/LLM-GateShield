package security

import (
	"regexp"

	"github.com/llm-gateshield/llm-gateshield/internal/config"
)

type Redactor struct {
	input  []compiledRedaction
	output []compiledRedaction
}

type compiledRedaction struct {
	name        string
	regex       *regexp.Regexp
	replaceWith string
}

func NewRedactor(cfg config.RedactionSet) (*Redactor, error) {
	input, err := compileRedactions(cfg.Input)
	if err != nil {
		return nil, err
	}
	output, err := compileRedactions(cfg.Output)
	if err != nil {
		return nil, err
	}
	return &Redactor{input: input, output: output}, nil
}

func (r *Redactor) ApplyInput(text string) (string, []string) {
	return applyRedactions(text, r.input)
}

func (r *Redactor) ApplyOutput(text string) (string, []string) {
	return applyRedactions(text, r.output)
}

func compileRedactions(rules []config.RedactionRule) ([]compiledRedaction, error) {
	out := make([]compiledRedaction, 0, len(rules))
	for _, rule := range rules {
		re, err := regexp.Compile(rule.Pattern)
		if err != nil {
			return nil, err
		}
		out = append(out, compiledRedaction{
			name:        rule.Name,
			regex:       re,
			replaceWith: rule.ReplaceWith,
		})
	}
	return out, nil
}

func applyRedactions(text string, rules []compiledRedaction) (string, []string) {
	applied := make([]string, 0)
	current := text
	for _, rule := range rules {
		replaced := rule.regex.ReplaceAllString(current, rule.replaceWith)
		if replaced != current {
			applied = append(applied, rule.name)
			current = replaced
		}
	}
	return current, applied
}
