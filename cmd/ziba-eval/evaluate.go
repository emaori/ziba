package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime/debug"
	"strings"
	"time"

	"github.com/emaori/ziba/internal/config"
	"github.com/emaori/ziba/internal/evaluation"
)

const reportDirectoryHelp = "new or existing report directory (default: temporary directory). Adds a filename suffix if needed"

// Evaluation deliberately bypasses config.Load/newSetup: neither production
// database configuration nor application migrations belong in an evaluation.
func evaluateCmd(ctx context.Context, args []string) error {
	if len(args) > 0 && (args[0] == "review" || args[0] == "compare") {
		return evaluateSavedCmd(args[0], args[1:])
	}
	flags := flag.NewFlagSet("ziba-eval", flag.ContinueOnError)
	flags.Usage = func() {
		fmt.Fprint(flags.Output(), `usage:
  ziba-eval [flags]
  ziba-eval review -report FILE -feedback FILE [-out DIR]
  ziba-eval compare -baseline FILE -candidate FILE [-out DIR]
  ziba-eval version

flags:
`)
		flags.PrintDefaults()
	}
	mode := flags.String("mode", "offline", "offline, live or replay")
	providers := flags.String("providers", "openai,claude", "comma-separated providers; live requires one")
	path := flags.String("suite", "", "custom version-1 JSON suite; default is embedded")
	cases := flags.String("cases", "", "comma-separated case IDs")
	tags := flags.String("tags", "", "comma-separated tags (any match)")
	split := flags.String("split", "", "development or heldout; empty runs both")
	repeat := flags.Int("repeat", 1, "trials per selected case/provider")
	out := flags.String("out", "", reportDirectoryHelp)
	baseline := flags.String("baseline", "", "compare against this report.json without changing it")
	replay := flags.String("replay", "", "saved report.json supplying frozen inputs and exchanges")
	database := flags.String("test-database-url", "", "explicit disposable PostgreSQL ziba_eval_* URL; never inherited")
	live := flags.Bool("allow-live", false, "explicitly authorize paid provider calls")
	requests := flags.Int("max-requests", 0, "live HTTP-attempt limit, including SDK retries")
	tokens := flags.Int("max-tokens", 0, "live cumulative token budget with conservative preflight reservation")
	output := flags.Int("max-output-tokens", 0, "live per-call output limit, including reasoning")
	fast := flags.String("fast-model", os.Getenv("ZIBA_FAST_MODEL"), "assessment model; required for live")
	capable := flags.String("capable-model", os.Getenv("ZIBA_CAPABLE_MODEL"), "summary model; required for live")
	fastEffort := flags.String("fast-effort", os.Getenv("ZIBA_FAST_EFFORT"), "OpenAI assessment reasoning effort")
	capableEffort := flags.String("capable-effort", os.Getenv("ZIBA_CAPABLE_EFFORT"), "OpenAI summary reasoning effort")
	code := flags.String("code-version", evaluationCodeVersion(), "build/revision identity recorded with results")
	timeout := flags.Duration("timeout", 10*time.Minute, "whole run deadline")
	list := flags.Bool("list", false, "list scenarios grouped by split, without running")
	progressMode := flags.String("progress", "auto", "progress display: auto, plain or off")
	var inputRate, outputRate *float64
	flags.Func("input-price", "currency units per million input tokens", func(s string) error { return parsePrice(s, &inputRate) })
	flags.Func("output-price", "currency units per million output tokens", func(s string) error { return parsePrice(s, &outputRate) })
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	suite, err := evaluation.DefaultSuite()
	if err != nil {
		return err
	}
	if *path != "" {
		f, e := os.Open(*path)
		if e != nil {
			return e
		}
		suite, err = evaluation.LoadSuite(f)
		f.Close()
		if err != nil {
			return err
		}
	}
	o := evaluation.Options{Mode: *mode, Providers: commaList(*providers), Cases: commaList(*cases), Tags: commaList(*tags), Split: *split, Repeat: *repeat, CodeVersion: *code, AllowLive: *live, FastModel: *fast, CapableModel: *capable, FastEffort: config.ReasoningEffort(*fastEffort), CapableEffort: config.ReasoningEffort(*capableEffort), MaxRequests: *requests, MaxTokens: *tokens, MaxOutputTokens: *output, InputRate: inputRate, OutputRate: outputRate, DatabaseURL: *database}
	if *replay != "" {
		if *mode != "replay" {
			return fmt.Errorf("replay file requires mode replay")
		}
		previous, e := readEvaluation(*replay)
		if e != nil {
			return e
		}
		if *path != "" {
			return fmt.Errorf("replay uses the saved suite; do not supply suite")
		}
		o.Replay = &previous
		suite = previous.Suite
		set := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { set[f.Name] = true })
		if !set["providers"] {
			o.Providers = previous.Selection.Providers
		}
		if !set["cases"] {
			o.Cases = previous.Selection.Cases
		}
		if !set["tags"] {
			o.Tags = previous.Selection.Tags
		}
		if !set["split"] {
			o.Split = previous.Selection.Split
		}
		if !set["repeat"] {
			o.Repeat = previous.Selection.Repeat
		}
		if !set["max-output-tokens"] {
			o.MaxOutputTokens = previous.MaxOutputTokens
		}
		if !set["fast-effort"] {
			o.FastEffort = previous.FastEffort
		}
		if !set["capable-effort"] {
			o.CapableEffort = previous.CapableEffort
		}
		if !set["fast-model"] {
			o.FastModel = previous.FastModel
		}
		if !set["capable-model"] {
			o.CapableModel = previous.CapableModel
		}
	}
	if o.FastEffort, err = config.ParseEffort("fast-effort", string(o.FastEffort)); err != nil {
		return err
	}
	if o.CapableEffort, err = config.ParseEffort("capable-effort", string(o.CapableEffort)); err != nil {
		return err
	}
	if *list {
		return listEvaluationCases(os.Stdout, suite)
	}
	if *baseline != "" {
		b, e := readEvaluation(*baseline)
		if e != nil {
			return e
		}
		o.Baseline = &b
	}
	if *mode == "live" {
		if len(o.Providers) == 1 && o.Providers[0] == "claude" {
			o.APIKey = os.Getenv("ANTHROPIC_API_KEY")
		} else {
			o.APIKey = os.Getenv("OPENAI_API_KEY")
		}
	}
	if *timeout <= 0 {
		return fmt.Errorf("timeout must be positive")
	}
	progress, err := newEvaluationProgress(os.Stderr, *progressMode, *mode)
	if err != nil {
		return err
	}
	o.Progress = progress.Update
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	r, err := evaluation.Run(ctx, suite, o)
	progress.Close(err)
	if err != nil {
		return err
	}
	progress.Diagnostics(r)
	r.Baseline = *baseline
	r.ReplayOf = *replay
	reportPath, err := evaluation.Save(*out, r)
	if err != nil {
		return err
	}
	fmt.Printf("Evaluation report: %s\n", reportPath)
	return evaluationResult(r)
}

func evaluateSavedCmd(command string, args []string) error {
	f := flag.NewFlagSet("ziba-eval "+command, flag.ContinueOnError)
	baseline := f.String("baseline", "", "baseline report.json (never modified)")
	candidate := f.String("candidate", "", "candidate report.json for comparison")
	report := f.String("report", "", "report.json to annotate")
	feedback := f.String("feedback", "", "edited feedback.json with boolean ratings and notes")
	out := f.String("out", "", reportDirectoryHelp)
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return fmt.Errorf("unexpected positional arguments")
	}
	var r evaluation.Report
	var err error
	if command == "review" {
		if *report == "" || *feedback == "" {
			return fmt.Errorf("review requires report and feedback")
		}
		r, err = readEvaluation(*report)
		if err != nil {
			return err
		}
		data, e := os.ReadFile(*feedback)
		if e != nil {
			return e
		}
		var items []evaluation.Feedback
		d := json.NewDecoder(strings.NewReader(string(data)))
		d.DisallowUnknownFields()
		if err = d.Decode(&items); err != nil {
			return err
		}
		if err = d.Decode(new(any)); err != io.EOF {
			return fmt.Errorf("feedback must contain one JSON array")
		}
		r, err = evaluation.ApplyFeedback(r, items)
		if err != nil {
			return err
		}
	} else {
		if *baseline == "" || *candidate == "" {
			return fmt.Errorf("compare requires baseline and candidate")
		}
		r, err = readEvaluation(*candidate)
		if err != nil {
			return err
		}
	}
	if *baseline != "" {
		b, e := readEvaluation(*baseline)
		if e != nil {
			return e
		}
		r.Differences = evaluation.Compare(b, r)
		r.Baseline = *baseline
	}
	reportPath, err := evaluation.Save(*out, r)
	if err != nil {
		return err
	}
	fmt.Printf("Evaluation report: %s\n", reportPath)
	return evaluationResult(r)
}

func readEvaluation(path string) (evaluation.Report, error) {
	f, err := os.Open(path)
	if err != nil {
		return evaluation.Report{}, err
	}
	defer f.Close()
	return evaluation.ReadReport(f)
}
func evaluationResult(r evaluation.Report) error {
	counts := map[evaluation.Status]int{}
	for _, res := range r.Results {
		counts[res.Status]++
	}
	fmt.Printf("PASS %d; FAIL %d; SKIP %d; NOT RUN %d; REVIEW %d\n", counts[evaluation.Pass], counts[evaluation.Fail], counts[evaluation.Skip], counts[evaluation.NotRun], counts[evaluation.ReviewNeeded])
	if r.Failed() {
		return fmt.Errorf("evaluation contains failed checks or baseline regressions")
	}
	if counts[evaluation.Pass]+counts[evaluation.Fail]+counts[evaluation.ReviewNeeded] == 0 {
		return fmt.Errorf("no evaluation cases ran; inspect skipped/not-run reasons")
	}
	return nil
}
func commaList(s string) []string {
	var values []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			values = append(values, v)
		}
	}
	return values
}
func parsePrice(s string, p **float64) error {
	var v *float64
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		return err
	}
	if v == nil || *v < 0 {
		return fmt.Errorf("price must be a nonnegative number")
	}
	*p = v
	return nil
}
func evaluationCodeVersion() string {
	label := version
	if info, ok := debug.ReadBuildInfo(); ok {
		revision, modified := "", ""
		for _, s := range info.Settings {
			if s.Key == "vcs.revision" {
				revision = s.Value
			}
			if s.Key == "vcs.modified" && s.Value == "true" {
				modified = "+modified"
			}
		}
		if revision != "" {
			if modified == "" {
				return revision
			}
			label = revision + modified
		}
	}
	// go run does not always embed VCS information. Fingerprint the actual
	// executable rather than labeling unrelated working trees simply "dev".
	if path, err := os.Executable(); err == nil {
		if f, err := os.Open(path); err == nil {
			defer f.Close()
			h := sha256.New()
			if _, err = io.Copy(h, f); err == nil {
				return fmt.Sprintf("%s:sha256:%x", label, h.Sum(nil))
			}
		}
	}
	return label + ":revision-unknown"
}
