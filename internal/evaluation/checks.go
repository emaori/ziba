package evaluation

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

func checkExpected(r Result, e Expected, summaryError, mechanical bool) []Check {
	var checks []Check
	add := func(name string, ok bool, want, got any) {
		status := Pass
		if !ok {
			status = Fail
		}
		checks = append(checks, Check{Name: name, Status: status, Expected: fmt.Sprint(want), Actual: fmt.Sprint(got)})
	}
	if !mechanical {
		add("assessment error", (r.Output.Error != "") == e.AssessmentError, e.AssessmentError, r.Output.Error != "")
		add("summary error", summaryError == e.SummaryError, e.SummaryError, summaryError)
	}
	o := r.Output
	if e.Categories != nil {
		add("categories", categoriesEqual(*e.Categories, o.Categories), joined(*e.Categories), joined(o.Categories))
	}
	for _, b := range []struct {
		name   string
		want   *Range
		actual *int
	}{{"relevance band", e.Relevance, scoreInt(o.Relevance)}, {"reading value band", e.ReadingValue, scoreInt(o.ReadingValue)}} {
		if b.want != nil {
			add(b.name, b.actual != nil && *b.actual >= b.want.Min && *b.actual <= b.want.Max, fmt.Sprintf("%d..%d", b.want.Min, b.want.Max), printPointer(b.actual))
		}
	}
	if e.UnknownValue != nil {
		add("unknown value", (o.ReadingValue == nil) == *e.UnknownValue, *e.UnknownValue, o.ReadingValue == nil)
	}
	if e.Quality != "" {
		add("content quality", o.Quality == e.Quality, e.Quality, o.Quality)
	}
	if e.Eligible != nil {
		add("eligibility", o.Eligible == *e.Eligible, *e.Eligible, o.Eligible)
	}
	if e.Priority != nil {
		add("priority", o.Priority != nil && int(*o.Priority) == *e.Priority, *e.Priority, printPointer(scoreInt(o.Priority)))
	}
	if e.Summary != nil {
		has := strings.TrimSpace(o.Summary) != ""
		add("summary present", has == *e.Summary, *e.Summary, has)
	}
	if e.Calls != nil {
		add("provider attempts", len(r.Exchanges) == *e.Calls, *e.Calls, len(r.Exchanges))
	}
	input, output := 0, 0
	for _, exchange := range r.Exchanges {
		input += exchange.InputTokens
		output += exchange.OutputTokens
		text := userText(r.Provider, exchange.Request)
		_, body, found := strings.Cut(text, "\n\n")
		if exchange.Stage == "assessment" && e.AssessmentTextRunes != nil {
			n := utf8.RuneCountInString(body)
			add("assessment body runes", found && n == *e.AssessmentTextRunes, *e.AssessmentTextRunes, n)
		}
		if exchange.Stage == "summary" && e.SummaryBody != nil {
			has := strings.TrimSpace(body) != ""
			add("summary trustworthy body", has == *e.SummaryBody, *e.SummaryBody, has)
		}
	}
	if e.InputTokens != nil {
		add("reported input tokens", input == *e.InputTokens, *e.InputTokens, input)
	}
	if e.OutputTokens != nil {
		add("reported output tokens", output == *e.OutputTokens, *e.OutputTokens, output)
	}
	// Pipeline accounting can legitimately omit tokens when assessment fails;
	// exchange totals still include every provider-reported attempt above.
	if !mechanical && o.Error == "" && len(r.Exchanges) > 0 {
		add("pipeline usage", o.InputTokens == input && o.OutputTokens == output, fmt.Sprintf("%d/%d", input, output), fmt.Sprintf("%d/%d", o.InputTokens, o.OutputTokens))
	}
	return checks
}

func scoreInt[T ~int](p *T) *int {
	if p == nil {
		return nil
	}
	v := int(*p)
	return &v
}
func printPointer(p *int) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprint(*p)
}

func checkRelations(r Report) []Check {
	var checks []Check
	for _, rel := range r.Suite.Relations {
		for _, a := range r.Results {
			if a.CaseID != rel.A {
				continue
			}
			b := findResult(r.Results, a.Provider, rel.B, a.Trial)
			check := Check{Name: fmt.Sprintf("%s/%s/%d", rel.ID, a.Provider, a.Trial), Expected: fmt.Sprintf("%s %s %s (tolerance %d)", rel.A, rel.Kind, rel.B, rel.Tolerance), Status: Skip}
			if b == nil || a.Status == Skip || a.Status == NotRun || b.Status == Skip || b.Status == NotRun || a.Output.Error != "" || b.Output.Error != "" {
				check.Actual = "both cases must have assessments"
				checks = append(checks, check)
				continue
			}
			ok := false
			switch rel.Kind {
			case "categories_equal":
				ok = categoriesEqual(a.Output.Categories, b.Output.Categories)
				check.Actual = joined(a.Output.Categories) + " / " + joined(b.Output.Categories)
			default:
				x, y := scoreInt(a.Output.ReadingValue), scoreInt(b.Output.ReadingValue)
				if rel.Kind == "relevance_within" {
					x, y = scoreInt(a.Output.Relevance), scoreInt(b.Output.Relevance)
				}
				if rel.Kind == "priority_above" {
					x, y = scoreInt(a.Output.Priority), scoreInt(b.Output.Priority)
				}
				check.Actual = printPointer(x) + " / " + printPointer(y)
				if x != nil && y != nil {
					switch rel.Kind {
					case "priority_above":
						ok = *x > *y
					case "value_not_higher":
						ok = *x <= *y+rel.Tolerance
					default:
						ok = abs(*x-*y) <= rel.Tolerance
					}
				}
			}
			check.Status = Pass
			if !ok {
				check.Status = Fail
			}
			checks = append(checks, check)
		}
	}
	return checks
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
