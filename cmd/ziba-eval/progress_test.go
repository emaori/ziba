package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/vbauerster/mpb/v8/decor"

	"github.com/emaori/ziba/internal/evaluation"
)

func TestProgressPlainKeepsStatusesAndSanitizesTerminalControls(t *testing.T) {
	var out bytes.Buffer
	p, err := newEvaluationProgress(&out, "plain", "offline")
	if err != nil {
		t.Fatal(err)
	}
	p.Update(evaluation.ProgressEvent{Stage: evaluation.ProgressRunStarted, Cases: 1, Total: 5})
	for trial, status := range []evaluation.Status{evaluation.Pass, evaluation.Fail, evaluation.Skip, evaluation.NotRun, evaluation.ReviewNeeded} {
		base := evaluation.ProgressEvent{CaseID: "case\x1b[2J\nname", Provider: "openai", Trial: trial + 1, Repeat: 5}
		base.Stage = evaluation.ProgressTestStarted
		p.Update(base)
		base.Stage, base.Status, base.Reason = evaluation.ProgressTestDone, status, "reason\r\n\x1b[31m"
		p.Update(base)
	}
	p.Update(evaluation.ProgressEvent{Stage: evaluation.ProgressRunChecks})
	p.Update(evaluation.ProgressEvent{Stage: evaluation.ProgressRunDone, Status: evaluation.Fail})
	p.Close(nil)
	text := out.String()
	for _, status := range []string{"PASS", "FAIL", "SKIP", "NOT RUN", "REVIEW"} {
		if !strings.Contains(text, status) {
			t.Fatalf("missing %s: %s", status, text)
		}
	}
	if strings.ContainsAny(text, "\x1b\r") || strings.Count(text, "[1/1]") != 1 || p.done != 4 {
		t.Fatalf("unsafe output or wrong count/grouping: %s", text)
	}
}

func TestProgressCommandPreservesSummaryAndReports(t *testing.T) {
	for _, mode := range []string{"auto", "plain", "off"} {
		t.Run(mode, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "report")
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestProgressCommandHelper$", "--", "-progress", mode, "-cases", "threshold-equal,threshold-below", "-out", dir)
			cmd.Env = append(os.Environ(), "ZIBA_EVAL_COMMAND_HELPER=1")
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("command: %v\n%s", err, stderr.String())
			}
			if !strings.HasSuffix(stdout.String(), "PASS 4; FAIL 0; SKIP 0; NOT RUN 88; REVIEW 0\n") {
				t.Fatalf("summary changed: %s", &stdout)
			}
			if strings.ContainsAny(stderr.String(), "\x1b\r") {
				t.Fatalf("nonterminal output contains cursor control: %q", stderr.String())
			}
			if mode == "off" && stderr.Len() != 0 {
				t.Fatalf("off printed progress: %s", &stderr)
			}
			if mode != "off" && (!strings.Contains(stderr.String(), "RUNNING") || strings.Count(stderr.String(), "[###] PASS") != 4) {
				t.Fatalf("progress missing: %s", &stderr)
			}
			for _, name := range []string{"report.json", "report.md", "feedback.json"} {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestProgressCommandHelper(t *testing.T) {
	if os.Getenv("ZIBA_EVAL_COMMAND_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			if err := run(os.Args[i+1:]); err != nil {
				fmt.Fprintln(os.Stderr, err)
				os.Exit(1)
			}
			os.Exit(0)
		}
	}
	os.Exit(2)
}

func TestProgressRejectsUnknownMode(t *testing.T) {
	if _, err := newEvaluationProgress(&bytes.Buffer{}, "garbage", "offline"); err == nil {
		t.Fatal("invalid progress mode accepted")
	}
}

func TestProgressColorDoesNotConsumeTerminalColumns(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		d := progressColorDecorator{Decorator: decor.Name("✓ PASS"), color: func() string { return "32" }, enabled: enabled}
		text, width := d.Decor(decor.Statistics{AvailableWidth: 40})
		if width != 6 || strings.Contains(text, "\x1b") != enabled {
			t.Fatalf("color consumed terminal columns: text=%q width=%d", text, width)
		}
	}
}

// Used by the PTY smoke check to inspect animation and resize/cancellation.
// Timing is confined to this opt-in test; normal evaluation adds no delays.
func TestProgressTerminalDemo(t *testing.T) {
	if os.Getenv("ZIBA_EVAL_TERMINAL_DEMO") != "1" {
		t.Skip("PTY smoke check only")
	}
	p, err := newEvaluationProgress(os.Stderr, "auto", "offline")
	if err != nil {
		t.Fatal(err)
	}
	suite, err := evaluation.DefaultSuite()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	o := evaluation.Options{Mode: "offline", Providers: []string{"openai", "claude"}, Cases: []string{"direct-evidence", "threshold-below"}, Repeat: 2}
	o.Progress = func(event evaluation.ProgressEvent) {
		p.Update(event)
		if event.Stage == evaluation.ProgressAssessing || event.Stage == evaluation.ProgressSummarizing {
			if os.Getenv("ZIBA_EVAL_DEMO_CANCEL") == "1" {
				cancel()
			}
			time.Sleep(200 * time.Millisecond)
		}
	}
	r, err := evaluation.Run(ctx, suite, o)
	p.Close(err)
	if err != nil {
		t.Fatal(err)
	}
	p.Diagnostics(r)
	_ = evaluationResult(r)
}
