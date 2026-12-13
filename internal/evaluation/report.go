package evaluation

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

func ratio(n, d int) *float64 {
	if d == 0 {
		return nil
	}
	v := float64(n) / float64(d)
	return &v
}

func calculateMetrics(r Report) Metrics {
	m := Metrics{TopK: 5}
	tp, fp, fn, bands, bandOK := 0, 0, 0, 0, 0
	for _, res := range r.Results {
		if res.Status == Skip || res.Status == NotRun || res.Output.Error != "" {
			continue
		}
		c := caseByID(r.Suite, res.CaseID)
		if c == nil {
			continue
		}
		if c.Expected.Categories != nil {
			m.ClassificationCases++
			for _, v := range res.Output.Categories {
				if slices.Contains(*c.Expected.Categories, v) {
					tp++
				} else {
					fp++
				}
			}
			for _, v := range *c.Expected.Categories {
				if !slices.Contains(res.Output.Categories, v) {
					fn++
				}
			}
		}
		for _, b := range []struct {
			expected *Range
			actual   *int
		}{{c.Expected.Relevance, scoreInt(res.Output.Relevance)}, {c.Expected.ReadingValue, scoreInt(res.Output.ReadingValue)}} {
			if b.expected != nil {
				bands++
				if b.actual != nil && *b.actual >= b.expected.Min && *b.actual <= b.expected.Max {
					bandOK++
				}
			}
		}
		if c.Expected.Eligible != nil {
			m.InclusionCases++
			if res.Output.Eligible && !*c.Expected.Eligible {
				m.UnwantedInclusions++
			}
			if !res.Output.Eligible && *c.Expected.Eligible {
				m.MissedWanted++
			}
		}
	}
	m.ClassificationPrecision = ratio(tp, tp+fp)
	m.ClassificationRecall = ratio(tp, tp+fn)
	m.BandAgreement = ratio(bandOK, bands)
	pairOK, pairN := 0, 0
	for _, c := range r.Relations {
		if c.Status == Skip {
			continue
		}
		id, _, _ := strings.Cut(c.Name, "/")
		if !slices.ContainsFunc(r.Suite.Relations, func(rel Relation) bool { return rel.ID == id && rel.Kind == "priority_above" }) {
			continue
		}
		pairN++
		if c.Status == Pass {
			pairOK++
		}
	}
	m.PairwiseAgreement = ratio(pairOK, pairN)
	supported, coverage, clear, ns, nc, ncl := 0, 0, 0, 0, 0, 0
	for _, f := range r.Feedback {
		if reviewed(f) {
			m.HumanReviewed++
		}
		if f.SummarySupported != nil {
			ns++
			if *f.SummarySupported {
				supported++
			}
		}
		if f.SummaryCoverage != nil {
			nc++
			if *f.SummaryCoverage {
				coverage++
			}
		}
		if f.SummaryClear != nil {
			ncl++
			if *f.SummaryClear {
				clear++
			}
		}
	}
	m.SummarySupported = ratio(supported, ns)
	m.SummaryCoverage = ratio(coverage, nc)
	m.SummaryClear = ratio(clear, ncl)
	groups := map[string][]Result{}
	for _, res := range r.Results {
		if res.Status != Skip && res.Status != NotRun && res.Output.Error == "" && res.Output.Eligible {
			key := fmt.Sprintf("%s/%d", res.Provider, res.Trial)
			groups[key] = append(groups[key], res)
		}
	}
	good := 0
	for _, results := range groups {
		slices.SortStableFunc(results, func(a, b Result) int {
			if a.Output.Priority == nil {
				if b.Output.Priority == nil {
					return strings.Compare(a.CaseID, b.CaseID)
				}
				return 1
			}
			if b.Output.Priority == nil {
				return -1
			}
			if *a.Output.Priority == *b.Output.Priority {
				return strings.Compare(a.CaseID, b.CaseID)
			}
			return int(*b.Output.Priority - *a.Output.Priority)
		})
		for _, res := range results[:min(5, len(results))] {
			if f := feedbackFor(r.Feedback, res); f != nil && f.WorthReading != nil {
				m.TopKReviewed++
				if *f.WorthReading {
					good++
				}
			}
		}
	}
	m.TopKValue = ratio(good, m.TopKReviewed)
	return m
}

func updateMetrics(r *Report) {
	r.Metrics = calculateMetrics(*r)
	r.ProviderMetrics = map[string]Metrics{}
	for _, provider := range []string{"openai", "claude"} {
		part := *r
		part.Results = nil
		part.Feedback = nil
		part.Relations = nil
		for _, res := range r.Results {
			if res.Provider == provider {
				part.Results = append(part.Results, res)
			}
		}
		if len(part.Results) == 0 {
			continue
		}
		for _, f := range r.Feedback {
			if f.Provider == provider {
				part.Feedback = append(part.Feedback, f)
			}
		}
		for _, c := range r.Relations {
			if strings.Contains(c.Name, "/"+provider+"/") {
				part.Relations = append(part.Relations, c)
			}
		}
		r.ProviderMetrics[provider] = calculateMetrics(part)
	}
}

func variations(r Report) []Variation {
	var out []Variation
	for _, c := range r.Suite.Cases {
		for _, provider := range []string{"openai", "claude"} {
			v := Variation{CaseID: c.ID, Provider: provider}
			rmin, rmax, wmin, wmax := 101, -1, 101, -1
			categories := map[string]bool{}
			for _, res := range r.Results {
				if res.CaseID != c.ID || res.Provider != provider || res.Output.Error != "" || res.Status == Skip || res.Status == NotRun {
					continue
				}
				v.Trials++
				if res.Output.Relevance != nil {
					x := int(*res.Output.Relevance)
					rmin = min(rmin, x)
					rmax = max(rmax, x)
				}
				if res.Output.ReadingValue != nil {
					x := int(*res.Output.ReadingValue)
					wmin = min(wmin, x)
					wmax = max(wmax, x)
				}
				cats := slices.Clone(res.Output.Categories)
				slices.Sort(cats)
				categories[hash(cats)] = true
			}
			if v.Trials > 1 {
				v.RelevanceSpan = max(0, rmax-rmin)
				v.ValueSpan = max(0, wmax-wmin)
				v.CategoryVariants = len(categories)
				out = append(out, v)
			}
		}
	}
	return out
}

func caseByID(s Suite, id string) *Case {
	for i := range s.Cases {
		if s.Cases[i].ID == id {
			return &s.Cases[i]
		}
	}
	return nil
}
func feedbackFor(items []Feedback, r Result) *Feedback {
	for i := range items {
		f := &items[i]
		if f.CaseID == r.CaseID && f.Provider == r.Provider && f.Trial == r.Trial {
			return f
		}
	}
	return nil
}
func reviewed(f Feedback) bool {
	return f.Classification != nil || f.Relevance != nil || f.ReadingValue != nil || f.WorthReading != nil || f.SummarySupported != nil || f.SummaryCoverage != nil || f.SummaryClear != nil
}

// ApplyFeedback returns a separately saved report. Annotations never rewrite a
// baseline or pretend that unreviewed dimensions have been accepted.
func ApplyFeedback(r Report, items []Feedback) (Report, error) {
	// Copy nested result slices before changing statuses/checks.
	r.Results = slices.Clone(r.Results)
	r.Feedback = slices.Clone(r.Feedback)
	r.Differences = nil
	r.Baseline = ""
	seen := map[string]bool{}
	for _, f := range items {
		key := fmt.Sprintf("%s/%s/%d", f.Provider, f.CaseID, f.Trial)
		res := findResult(r.Results, f.Provider, f.CaseID, f.Trial)
		if seen[key] || res == nil || res.Status == NotRun || res.Status == Skip {
			return r, fmt.Errorf("invalid or duplicate review %s", key)
		}
		seen[key] = true
		if existing := feedbackFor(r.Feedback, *res); existing != nil {
			*existing = f
		} else {
			r.Feedback = append(r.Feedback, f)
		}
	}
	for i := range r.Results {
		res := &r.Results[i]
		f := feedbackFor(r.Feedback, *res)
		if f == nil {
			continue
		}
		var checks []Check
		for _, c := range res.Checks {
			if !strings.HasPrefix(c.Name, "human: ") {
				checks = append(checks, c)
			}
		}
		complete := true
		dimensions := []struct {
			name  string
			value *bool
		}{{"classification", f.Classification}, {"relevance", f.Relevance}, {"reading value", f.ReadingValue}}
		if res.Output.Summary != "" {
			dimensions = append(dimensions, struct {
				name  string
				value *bool
			}{"summary supported", f.SummarySupported}, struct {
				name  string
				value *bool
			}{"summary coverage", f.SummaryCoverage}, struct {
				name  string
				value *bool
			}{"summary clear", f.SummaryClear})
		}
		for _, d := range dimensions {
			status := ReviewNeeded
			actual := "unreviewed"
			if d.value == nil {
				complete = false
			} else {
				status = Pass
				actual = fmt.Sprint(*d.value)
				if !*d.value {
					status = Fail
				}
			}
			checks = append(checks, Check{Name: "human: " + d.name, Status: status, Expected: "true", Actual: actual})
		}
		res.Checks = checks
		res.Status = checksStatus(checks)
		res.Reason = ""
		if !complete && res.Status == Pass {
			res.Status = ReviewNeeded
			res.Reason = "some rubric dimensions remain unreviewed"
		}
	}
	updateMetrics(&r)
	return r, nil
}

// Compare flags failed requirements and negative human judgments, while score
// movement inside agreed bands and prose changes remain visible observations.
func Compare(base, candidate Report) []Difference {
	var differences []Difference
	settings := Difference{CaseID: "run settings", Comparable: true}
	for _, v := range []struct {
		name          string
		before, after any
	}{{"code", base.CodeVersion, candidate.CodeVersion}, {"policy", base.Policy, candidate.Policy}, {"evidence", base.Evidence, candidate.Evidence}, {"fast model", base.FastModel, candidate.FastModel}, {"capable model", base.CapableModel, candidate.CapableModel}, {"fast effort", base.FastEffort, candidate.FastEffort}, {"capable effort", base.CapableEffort, candidate.CapableEffort}, {"output limit", base.MaxOutputTokens, candidate.MaxOutputTokens}} {
		if fmt.Sprint(v.before) != fmt.Sprint(v.after) {
			settings.Changes = append(settings.Changes, fmt.Sprintf("%s %v -> %v", v.name, v.before, v.after))
		}
	}
	if len(settings.Changes) > 0 {
		differences = append(differences, settings)
	}
	for _, after := range candidate.Results {
		before := findResult(base.Results, after.Provider, after.CaseID, after.Trial)
		d := Difference{CaseID: after.CaseID, Provider: after.Provider, Trial: after.Trial}
		if before == nil {
			d.Changes = []string{"new case/trial"}
			differences = append(differences, d)
			continue
		}
		d.Comparable = before.InputHash == after.InputHash
		if !d.Comparable {
			d.Changes = []string{"input, script, expectations or rubric changed; explicit baseline review required"}
			differences = append(differences, d)
			continue
		}
		if before.Status != after.Status {
			d.Changes = append(d.Changes, fmt.Sprintf("status %s -> %s", before.Status, after.Status))
		}
		if before.Versions != after.Versions {
			d.Changes = append(d.Changes, "prompt/schema fingerprint changed")
		}
		if !slices.EqualFunc(before.Exchanges, after.Exchanges, func(a, b Exchange) bool { return a.Stage == b.Stage && a.RequestHash == b.RequestHash }) {
			d.Changes = append(d.Changes, "request fingerprints changed")
		}
		if !categoriesEqual(before.Output.Categories, after.Output.Categories) {
			d.Changes = append(d.Changes, "categories changed")
		}
		for _, v := range []struct {
			name string
			a, b *int
		}{{"relevance", scoreInt(before.Output.Relevance), scoreInt(after.Output.Relevance)}, {"reading value", scoreInt(before.Output.ReadingValue), scoreInt(after.Output.ReadingValue)}, {"priority", scoreInt(before.Output.Priority), scoreInt(after.Output.Priority)}} {
			if printPointer(v.a) != printPointer(v.b) {
				d.Changes = append(d.Changes, fmt.Sprintf("%s %s -> %s", v.name, printPointer(v.a), printPointer(v.b)))
			}
		}
		if before.Output.Eligible != after.Output.Eligible {
			d.Changes = append(d.Changes, "eligibility changed")
		}
		if before.Output.Quality != after.Output.Quality {
			d.Changes = append(d.Changes, "content quality changed")
		}
		if before.Output.Summary != after.Output.Summary {
			d.Changes = append(d.Changes, "summary wording changed; review facts and coverage")
		}
		for _, check := range after.Checks {
			if check.Status != Fail {
				continue
			}
			old := slices.IndexFunc(before.Checks, func(c Check) bool { return c.Name == check.Name })
			if old < 0 || before.Checks[old].Status != Fail {
				d.Regression = true
				d.Changes = append(d.Changes, "new failure: "+check.Name)
			}
		}
		if (after.Status == Skip || after.Status == NotRun) && (before.Status == Pass || before.Status == ReviewNeeded) {
			d.Regression = true
			d.Changes = append(d.Changes, "previously exercised case no longer ran")
		}
		if len(d.Changes) > 0 {
			differences = append(differences, d)
		}
	}
	for _, before := range base.Results {
		if len(before.Exchanges) > 0 && findResult(candidate.Results, before.Provider, before.CaseID, before.Trial) == nil {
			differences = append(differences, Difference{CaseID: before.CaseID, Provider: before.Provider, Trial: before.Trial, Changes: []string{"case/trial absent from candidate"}, Regression: true})
		}
	}
	for _, group := range []struct {
		name          string
		before, after []Check
	}{{"relations", base.Relations, candidate.Relations}, {"database", base.Database, candidate.Database}, {"run", base.RunChecks, candidate.RunChecks}} {
		for _, c := range group.after {
			old := slices.IndexFunc(group.before, func(b Check) bool { return b.Name == c.Name })
			if c.Status == Fail && (old < 0 || group.before[old].Status != Fail) {
				differences = append(differences, Difference{CaseID: group.name + "/" + c.Name, Changes: []string{"new failure"}, Comparable: true, Regression: true})
			}
		}
		for _, before := range group.before {
			if before.Status != Pass {
				continue
			}
			after := slices.IndexFunc(group.after, func(c Check) bool { return c.Name == before.Name })
			if after < 0 || group.after[after].Status == Skip || group.after[after].Status == NotRun {
				differences = append(differences, Difference{CaseID: group.name + "/" + before.Name, Changes: []string{"previously exercised check no longer ran"}, Comparable: true, Regression: true})
			}
		}
	}
	return differences
}

func ReadReport(reader io.Reader) (Report, error) {
	var r Report
	d := json.NewDecoder(io.LimitReader(reader, 32<<20))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return r, err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return r, fmt.Errorf("report must contain one object")
	}
	if r.Version != 1 || r.SuiteHash != hash(r.Suite) {
		return r, fmt.Errorf("unsupported report or changed suite snapshot")
	}
	if r.Evidence != "scripted" && r.Evidence != "model" {
		return r, fmt.Errorf("report is missing its evidence type")
	}
	seen := map[string]bool{}
	for _, res := range r.Results {
		key := fmt.Sprintf("%s/%s/%d", res.Provider, res.CaseID, res.Trial)
		c := caseByID(r.Suite, res.CaseID)
		if seen[key] || c == nil || res.Trial < 1 || res.InputHash != caseHash(*c) {
			return r, fmt.Errorf("invalid result identity or changed case snapshot: %s", key)
		}
		seen[key] = true
	}
	return r, nil
}

// Save writes a report and feedback to dir and returns the Markdown path.
// If any filename is taken, all three files receive the same unique suffix.
func Save(dir string, r Report) (string, error) {
	report, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", err
	}
	feedback, err := json.MarshalIndent(r.Feedback, "", "  ")
	if err != nil {
		return "", err
	}
	report = append(report, '\n')
	feedback = append(feedback, '\n')
	markdown := []byte(Markdown(r))

	if dir == "" {
		dir, err = os.MkdirTemp("", "ziba-evaluation-")
		if err != nil {
			return "", err
		}
	} else if err := os.Mkdir(dir, 0700); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return "", fmt.Errorf("create report directory: %w", err)
		}
		info, err := os.Stat(dir)
		if err != nil {
			return "", err
		}
		if !info.IsDir() {
			return "", fmt.Errorf("report output path %q is not a directory", dir)
		}
	}

	timestamp := time.Now().UTC().Format("2006-01-02T15-04-05Z")
	suffix := ""
	for attempt := 1; ; attempt++ {
		name := "report" + suffix
		occupied, err := writeReportFiles(dir, []reportFile{
			{name + ".json", report},
			{"feedback" + suffix + ".json", feedback},
			{name + ".md", markdown},
		})
		if err != nil {
			return "", err
		}
		if !occupied {
			return filepath.Join(dir, name+".md"), nil
		}
		suffix = "-" + timestamp
		if attempt > 1 {
			suffix += fmt.Sprintf("-%d", attempt)
		}
	}
}

type reportFile struct {
	name string
	data []byte
}

// Claim all report filenames before writing so overlapping runs cannot
// overwrite each other. Release any files we claimed if the save fails.
func writeReportFiles(dir string, files []reportFile) (occupied bool, err error) {
	opened := make([]*os.File, 0, len(files))
	defer func() {
		for _, f := range opened {
			err = errors.Join(err, f.Close())
		}
		if occupied || err != nil {
			for _, f := range opened {
				err = errors.Join(err, os.Remove(f.Name()))
			}
		}
	}()
	for _, file := range files {
		f, err := os.OpenFile(filepath.Join(dir, file.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(err, os.ErrExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		opened = append(opened, f)
	}
	for i, f := range opened {
		if _, err := f.Write(files[i].data); err != nil {
			return false, err
		}
	}
	return false, nil
}

func Markdown(r Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Ziba evaluation\n\nMode: **%s**. Code: `%s`. Suite: `%s` (`%s`).\n\n", r.Mode, r.CodeVersion, r.Suite.Name, r.SuiteHash)
	fmt.Fprintf(&b, "Evidence: **%s**. Selection: providers %s; cases %s; tags %s; split %s; repeats %d.\n\n", r.Evidence, joined(r.Selection.Providers), joined(r.Selection.Cases), joined(r.Selection.Tags), r.Selection.Split, r.Selection.Repeat)
	if r.Baseline != "" {
		fmt.Fprintf(&b, "Baseline: %s.\n\n", cell(r.Baseline))
	}
	if r.ReplayOf != "" {
		fmt.Fprintf(&b, "Replayed from: %s.\n\n", cell(r.ReplayOf))
	}
	if r.Evidence == "scripted" {
		b.WriteString("Offline PASS validates application mechanics using invented replies. It does not establish model quality.\n\n")
	} else {
		b.WriteString("REVIEW means automated criteria passed, with semantic or summary rubric dimensions awaiting human judgment.\n\n")
	}
	fmt.Fprintf(&b, "Models: `%s` / `%s`; effort: `%s` / `%s`. Policy: %s.\n\nRequests: %d / %d; reported input/output tokens: %d / %d; token budget: %d; output limit: %d; exchanges without reported usage: %d. Elapsed: %s.\n\n", r.FastModel, r.CapableModel, r.FastEffort, r.CapableEffort, r.Policy, r.Requests, r.MaxRequests, r.InputTokens, r.OutputTokens, r.MaxTokens, r.MaxOutputTokens, r.UnreportedUsage, r.Finished.Sub(r.Started))
	if r.EstimatedCost != nil {
		fmt.Fprintf(&b, "Estimated currency units at supplied prices: %.6f.\n\n", *r.EstimatedCost)
	}
	metrics, _ := json.MarshalIndent(r.Metrics, "", "  ")
	fmt.Fprintf(&b, "Metrics (null means no denominator; offline metrics reflect scripts):\n\n```json\n%s\n```\n\n", metrics)
	byProvider, _ := json.MarshalIndent(r.ProviderMetrics, "", "  ")
	fmt.Fprintf(&b, "Per-provider metrics:\n\n```json\n%s\n```\n\n", byProvider)
	b.WriteString("## Rule and scenario matrix\n\n| Rule | Product rule | Test plan | Scenarios |\n| --- | --- | --- | --- |\n")
	for _, rule := range r.Suite.Rules {
		var ids []string
		for _, c := range r.Suite.Cases {
			if slices.Contains(c.Rules, rule.ID) {
				ids = append(ids, c.ID)
			}
		}
		fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cell(rule.ID), cell(rule.Description), cell(joined(rule.TestPlan)), cell(joined(ids)))
	}
	b.WriteString("\n## Results\n\n| Case | Provider/trial | Status | Relevance | Value | Priority | Eligible |\n| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, res := range r.Results {
		fmt.Fprintf(&b, "| %s | %s/%d | %s | %s | %s | %s | %t |\n", cell(res.CaseID), res.Provider, res.Trial, res.Status, printPointer(scoreInt(res.Output.Relevance)), printPointer(scoreInt(res.Output.ReadingValue)), printPointer(scoreInt(res.Output.Priority)), res.Output.Eligible)
	}
	for _, res := range r.Results {
		fmt.Fprintf(&b, "\n### %s — %s/%d (%s)\n\n%s\n\n", res.CaseID, res.Provider, res.Trial, res.Status, res.Reason)
		c := caseByID(r.Suite, res.CaseID)
		if c == nil {
			continue
		}
		fmt.Fprintf(&b, "%s Split: %s. Rules: %s.\n\n", c.Description, c.Split, joined(c.Rules))
		if res.Status == NotRun || res.Status == Skip {
			continue
		}
		b.WriteString("| Check | Status | Expected | Actual |\n| --- | --- | --- | --- |\n")
		for _, check := range res.Checks {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cell(check.Name), check.Status, cell(check.Expected), cell(check.Actual))
		}
		fmt.Fprintf(&b, "\nCategories: %s. Content: %s (%s). Reason: %s.\n\nSummary:\n\n%s\n\n", cell(joined(res.Output.Categories)), res.Output.Quality, cell(res.Output.ContentReason), cell(res.Output.Reason), cell(res.Output.Summary))
		if res.Output.Error != "" {
			fmt.Fprintf(&b, "Error: %s\n\n", cell(res.Output.Error))
		}
		fmt.Fprintf(&b, "Gold facts: %s\n\nReview rubric: %s\n\n", cell(joined(c.Facts)), cell(joined(c.Rubric)))
		text := c.Input.Text
		if len([]rune(text)) > 4000 {
			text = string([]rune(text)[:2000]) + "\n[…full frozen input in report.json…]\n" + string([]rune(text)[len([]rune(text))-1000:])
		}
		frozen, _ := json.MarshalIndent(struct {
			Input     Input
			Interests any
		}{Input: Input{Title: c.Input.Title, URL: c.Input.URL, Source: c.Input.Source, Text: text}, Interests: c.Interests}, "", "  ")
		fmt.Fprintf(&b, "<details><summary>Frozen input and interests</summary>\n\n```json\n%s\n```\n\n</details>\n\nPrompt/schema fingerprints: `%s` / `%s`. Exchanges: %d; latency: %d ms.\n", frozen, res.Versions.Prompts, res.Versions.Schema, len(res.Exchanges), res.DurationMS)
		if f := feedbackFor(r.Feedback, res); f != nil {
			data, _ := json.Marshal(f)
			fmt.Fprintf(&b, "\nFeedback: `%s`\n", data)
		}
	}
	for _, group := range []struct {
		name   string
		checks []Check
	}{{"Controlled comparisons", r.Relations}, {"Database rules", r.Database}, {"Run completion", r.RunChecks}} {
		fmt.Fprintf(&b, "\n## %s\n\n| Check | Status | Expected | Actual |\n| --- | --- | --- | --- |\n", group.name)
		for _, c := range group.checks {
			fmt.Fprintf(&b, "| %s | %s | %s | %s |\n", cell(c.Name), c.Status, cell(c.Expected), cell(c.Actual))
		}
	}
	if len(r.Variation) > 0 {
		data, _ := json.MarshalIndent(r.Variation, "", "  ")
		fmt.Fprintf(&b, "\n## Repeat variation\n\n```json\n%s\n```\n", data)
	}
	if len(r.Differences) > 0 {
		b.WriteString("\n## Baseline comparison\n\n")
		for _, d := range r.Differences {
			fmt.Fprintf(&b, "- %s %s/%d; comparable=%t; regression=%t: %s\n", d.CaseID, d.Provider, d.Trial, d.Comparable, d.Regression, joined(d.Changes))
		}
	}
	return b.String()
}

func cell(s string) string {
	s = strings.ReplaceAll(s, "|", "\\|")
	s = strings.ReplaceAll(s, "\n", " ")
	return strings.ReplaceAll(s, "`", "'")
}
