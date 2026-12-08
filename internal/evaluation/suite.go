package evaluation

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/config"
)

//go:embed scenarios.json
var defaultSuite []byte

func DefaultSuite() (Suite, error) { return LoadSuite(bytes.NewReader(defaultSuite)) }

// LoadSuite rejects misspelled fields and broken references before any calls.
// Materialized text is saved with each report so replay needs no external files.
func LoadSuite(reader io.Reader) (Suite, error) {
	var suite Suite
	decoder := json.NewDecoder(io.LimitReader(reader, 16<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&suite); err != nil {
		return suite, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return suite, fmt.Errorf("suite must contain one JSON object")
	}
	if suite.Version != 1 || suite.Name == "" || len(suite.Rules) == 0 || len(suite.Cases) == 0 {
		return suite, fmt.Errorf("suite requires version 1, name, rules and cases")
	}
	rules, cases := map[string]bool{}, map[string]bool{}
	for _, r := range suite.Rules {
		if r.ID == "" || rules[r.ID] || r.Description == "" || len(r.TestPlan) == 0 {
			return suite, fmt.Errorf("invalid or duplicate rule %q", r.ID)
		}
		rules[r.ID] = true
	}
	for i := range suite.Cases {
		c := &suite.Cases[i]
		if c.ID == "" || cases[c.ID] || c.Description == "" || len(c.Rules) == 0 || !slices.Contains([]string{"development", "heldout"}, c.Split) {
			return suite, fmt.Errorf("invalid or duplicate case %q", c.ID)
		}
		cases[c.ID] = true
		for _, r := range c.Rules {
			if !rules[r] {
				return suite, fmt.Errorf("case %s references unknown rule %s", c.ID, r)
			}
		}
		if err := config.ValidateInterests(c.Interests); err != nil {
			return suite, fmt.Errorf("case %s: %w", c.ID, err)
		}
		topics := map[string]bool{}
		for _, t := range c.Interests.Topics {
			if topics[t.Topic] {
				return suite, fmt.Errorf("case %s has duplicate interest %s", c.ID, t.Topic)
			}
			topics[t.Topic] = true
		}
		if len(c.Rubric) == 0 || (!c.OfflineOnly && len(c.Facts) == 0) {
			return suite, fmt.Errorf("case %s requires a rubric and semantic gold facts", c.ID)
		}
		if c.Input.Title == "" || c.Input.URL == "" {
			return suite, fmt.Errorf("case %s needs frozen title and URL", c.ID)
		}
		if c.Input.Repeat < 0 || c.Input.Repeat > 100000 || utf8.RuneCountInString(c.Input.Text)*max(1, c.Input.Repeat)+utf8.RuneCountInString(c.Input.Suffix) > 200000 {
			return suite, fmt.Errorf("case %s exceeds fixture text limit", c.ID)
		}
		c.Input.Text = strings.Repeat(c.Input.Text, max(1, c.Input.Repeat)) + c.Input.Suffix
		c.Input.Repeat, c.Input.Suffix = 0, ""
		for _, e := range []*Expected{&c.Expected, c.OfflineExpected} {
			if e == nil {
				continue
			}
			if e.Quality != "" && !slices.Contains([]string{"complete", "limited", "mismatched", "unavailable"}, string(e.Quality)) {
				return suite, fmt.Errorf("case %s has invalid expected content quality", c.ID)
			}
			if e.Priority != nil && (*e.Priority < 0 || *e.Priority > 100) {
				return suite, fmt.Errorf("case %s has invalid expected priority", c.ID)
			}
			for _, r := range []*Range{e.Relevance, e.ReadingValue} {
				if r != nil && (r.Min < 0 || r.Max > 100 || r.Min > r.Max) {
					return suite, fmt.Errorf("case %s has invalid band", c.ID)
				}
			}
			if e.Categories != nil {
				for _, category := range *e.Categories {
					if !slices.ContainsFunc(c.Interests.Topics, func(t config.Interest) bool { return t.Topic == category }) {
						return suite, fmt.Errorf("case %s expects unconfigured category %s", c.ID, category)
					}
				}
			}
		}
		if len(c.Script) == 0 {
			return suite, fmt.Errorf("case %s needs an offline script", c.ID)
		}
		for _, reply := range c.Script {
			if !slices.Contains([]string{"assessment", "summary"}, reply.Stage) || !json.Valid(reply.Result) || reply.InputTokens < 0 || reply.OutputTokens < 0 {
				return suite, fmt.Errorf("case %s has invalid reply", c.ID)
			}
		}
	}
	relations := map[string]bool{}
	for _, r := range suite.Relations {
		if r.ID == "" || relations[r.ID] || !cases[r.A] || !cases[r.B] || r.A == r.B || r.Tolerance < 0 || !slices.Contains([]string{"priority_above", "categories_equal", "relevance_within", "value_within", "value_not_higher"}, r.Kind) {
			return suite, fmt.Errorf("invalid relation %q", r.ID)
		}
		relations[r.ID] = true
		for _, rule := range r.Rules {
			if !rules[rule] {
				return suite, fmt.Errorf("relation %s references unknown rule", r.ID)
			}
		}
	}
	return suite, nil
}

func hash(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func caseHash(c Case) string {
	// Expectations and rubrics are part of comparability, not just article text.
	return hash(c)
}
