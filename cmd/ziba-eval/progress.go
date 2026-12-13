package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/mattn/go-runewidth"
	"github.com/vbauerster/cupwriter"
	"github.com/vbauerster/mpb/v8"
	"github.com/vbauerster/mpb/v8/decor"

	"github.com/emaori/ziba/internal/evaluation"
)

type evaluationProgress struct {
	out                        io.Writer
	mode, runMode              string
	terminal, color, started   bool
	width                      int
	total, cases, done, caseNo int
	caseID                     string
	startedAt                  time.Time
	container                  *mpb.Progress
	overall, checks            *mpb.Bar
	active                     *evaluationTestProgress
	caseMessages               []string
	finished                   bool
}

type evaluationTestProgress struct {
	label     string
	startedAt time.Time
	bar       *mpb.Bar
	state     atomic.Value // immutable testProgressState snapshots read by mpb
}

type testProgressState struct {
	activity string
	status   evaluation.Status
	duration time.Duration
}

// Color after the decorator measures its text. ANSI escape sequences occupy no
// terminal columns and must not consume the space reserved for the bar.
type progressColorDecorator struct {
	decor.Decorator
	color   func() string
	enabled bool
}

func (d progressColorDecorator) Decor(stats decor.Statistics) (string, int) {
	text, width := d.Decorator.Decor(stats)
	if d.enabled {
		text = "\x1b[" + d.color() + "m" + text + "\x1b[0m"
	}
	return text, width
}

func newEvaluationProgress(out io.Writer, mode, runMode string) (*evaluationProgress, error) {
	if mode != "auto" && mode != "plain" && mode != "off" {
		return nil, fmt.Errorf("progress must be auto, plain or off")
	}
	console := cupwriter.New(out, false)
	width := 80
	if console.IsTerminal() {
		if columns, _, err := console.GetTermSize(); err == nil && columns > 0 {
			width = columns
		}
	}
	ci := os.Getenv("CI")
	terminal := mode == "auto" && console.IsTerminal() && width >= 40 && os.Getenv("TERM") != "dumb" && (ci == "" || ci == "0" || ci == "false")
	return &evaluationProgress{out: out, mode: mode, runMode: runMode, width: width, terminal: terminal, color: terminal && os.Getenv("NO_COLOR") == ""}, nil
}

func (p *evaluationProgress) Update(event evaluation.ProgressEvent) {
	if p.mode == "off" {
		return
	}
	switch event.Stage {
	case evaluation.ProgressRunStarted:
		p.started, p.startedAt = true, time.Now()
		p.total, p.cases = event.Total, event.Cases
		fmt.Fprintf(p.out, "%s  %s\n%d cases · %d tests\n", p.paint("Ziba evaluation", "1"), progressText(p.runMode), p.cases, p.total)
	case evaluation.ProgressTestStarted:
		if p.caseID != event.CaseID {
			p.finishCase()
			p.caseID, p.caseNo = event.CaseID, p.caseNo+1
			fmt.Fprintf(p.out, "\n%s  [%d/%d]\n", p.paint(progressText(event.CaseID), "1"), p.caseNo, p.cases)
			p.startContainer()
		}
		label := event.Provider
		if event.Repeat > 1 {
			label = fmt.Sprintf("%s #%d/%d", label, event.Trial, event.Repeat)
		}
		p.active = &evaluationTestProgress{label: progressText(label), startedAt: time.Now()}
		p.active.state.Store(testProgressState{activity: "Starting"})
		if p.terminal {
			p.active.bar = p.newTestBar(p.active)
		} else {
			p.plainTestLine(p.active.label, "---", "RUNNING", "")
		}
	case evaluation.ProgressAssessing, evaluation.ProgressAssessed, evaluation.ProgressSummarizing, evaluation.ProgressSummarized, evaluation.ProgressChecking:
		if p.active == nil {
			return
		}
		activity, step := "Assessing", int64(0)
		switch event.Stage {
		case evaluation.ProgressAssessed:
			activity, step = "Assessed", 1
		case evaluation.ProgressSummarizing:
			activity, step = "Summarizing", 1
		case evaluation.ProgressSummarized:
			activity, step = "Summarized", 2
		case evaluation.ProgressChecking:
			activity, step = "Checking", 2
		}
		p.active.state.Store(testProgressState{activity: activity})
		if p.active.bar != nil {
			p.active.bar.SetCurrent(step)
		}
	case evaluation.ProgressTestDone:
		if p.active == nil {
			return
		}
		p.active.state.Store(testProgressState{activity: string(event.Status), status: event.Status, duration: event.Duration})
		if event.Status != evaluation.NotRun {
			p.done++
		}
		if p.terminal {
			if event.Status == evaluation.Skip || event.Status == evaluation.NotRun {
				p.active.bar.Abort(false)
			} else {
				p.active.bar.SetCurrent(3)
			}
			p.overall.SetCurrent(int64(p.done))
		} else {
			bar := "###"
			if event.Status == evaluation.Skip || event.Status == evaluation.NotRun {
				bar = "---"
			}
			p.plainTestLine(p.active.label, bar, string(event.Status), progressDuration(event.Duration))
		}
		if event.Reason != "" && event.Status != evaluation.ReviewNeeded {
			if p.container != nil {
				p.caseMessages = append(p.caseMessages, fmt.Sprintf("    %s: %s", p.active.label, progressText(event.Reason)))
			} else {
				fmt.Fprintf(p.out, "    %s\n", progressText(event.Reason))
			}
		}
		p.active = nil
	case evaluation.ProgressRunChecks:
		p.finishCase()
		fmt.Fprintln(p.out, "\nFinal checks")
		p.startContainer()
		if p.terminal {
			p.checks = p.container.AddSpinner(1, mpb.BarWidth(1), mpb.BarFillerOnComplete("✓"), mpb.PrependDecorators(decor.Name("  Rules and database")), mpb.AppendDecorators(decor.OnComplete(decor.Elapsed(decor.ET_STYLE_GO), "done")))
		} else {
			fmt.Fprintln(p.out, "  Relations and database checks: RUNNING")
		}
	case evaluation.ProgressRunDone:
		if p.checks != nil {
			p.checks.SetCurrent(1)
		}
		if p.overall != nil {
			if event.Reason == "" {
				p.overall.EnableTriggerComplete()
			} else {
				p.overall.Abort(false)
			}
		}
		if p.container != nil {
			p.container.Wait()
			p.container = nil
		} else {
			fmt.Fprintln(p.out, "  Relations and database checks: done")
		}
		fmt.Fprintf(p.out, "\n%s  %d/%d tests · %s\n\n", p.paint(string(event.Status), progressStatusColor(event.Status)), p.done, p.total, progressDuration(event.Duration))
		if event.Status == evaluation.ReviewNeeded {
			fmt.Fprintln(p.out, "Automatic checks passed; review the saved results to judge answer quality.")
		}
		p.finished = true
	}
}

func (p *evaluationProgress) startContainer() {
	if !p.terminal {
		return
	}
	p.container = mpb.New(mpb.WithOutput(p.out), mpb.WithWidth(100), mpb.WithRefreshRate(80*time.Millisecond), mpb.PopCompletedMode())
	p.overall = p.container.New(0, progressBarStyle(), mpb.BarPriority(100000), mpb.BarNoPop(),
		mpb.PrependDecorators(decor.Name("  Overall")),
		mpb.AppendDecorators(decor.Any(func(s decor.Statistics) string {
			text := fmt.Sprintf("%d/%d tests · %s", s.Current, p.total, progressDuration(time.Since(p.startedAt)))
			return runewidth.Truncate(text, max(0, s.AvailableWidth-8), "…")
		})))
	// Keep the overall bar alive through the final cross-case/SQL checks.
	p.overall.SetTotal(int64(p.total), false)
	p.overall.SetCurrent(int64(p.done))
}

func (p *evaluationProgress) newTestBar(test *evaluationTestProgress) *mpb.Bar {
	color := func() string { return progressStatusColor(test.state.Load().(testProgressState).status) }
	return p.container.New(3, progressBarStyle(),
		mpb.PrependDecorators(progressColorDecorator{Decorator: decor.Any(func(s decor.Statistics) string {
			state := test.state.Load().(testProgressState)
			icon := progressIcon(state.status)
			if state.status == "" {
				frames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
				icon = frames[(time.Since(test.startedAt)/(80*time.Millisecond))%time.Duration(len(frames))]
			}
			width := max(4, min(15, s.AvailableWidth/3))
			label := runewidth.Truncate(test.label, width, "…")
			return "  " + icon + " " + fmt.Sprintf("%-*s", width, label)
		}), color: color, enabled: p.color}),
		mpb.AppendDecorators(progressColorDecorator{Decorator: decor.Any(func(s decor.Statistics) string {
			state := test.state.Load().(testProgressState)
			duration := state.duration
			if state.status == "" {
				duration = time.Since(test.startedAt)
			}
			// Reserve space for the bar and its surrounding spaces at narrow widths.
			width := max(0, s.AvailableWidth-10)
			label := fmt.Sprintf("%s · %s", state.activity, progressDuration(duration))
			if runewidth.StringWidth(label) > width {
				label = state.activity
			}
			return runewidth.Truncate(label, width, "…")
		}), color: color, enabled: p.color}))
}

func progressBarStyle() mpb.BarFillerBuilder {
	return mpb.BarStyle().Lbound("[").Rbound("]").Filler("█").Tip("█").Padding("░")
}

func (p *evaluationProgress) plainTestLine(label, bar, status, duration string) {
	if p.width < 60 {
		fmt.Fprintf(p.out, "  %s\n    [%s] %s %s\n", label, bar, status, duration)
		return
	}
	fmt.Fprintf(p.out, "  %-18s [%s] %-7s %s\n", label, bar, status, duration)
}

func (p *evaluationProgress) finishCase() {
	if p.container != nil {
		p.overall.Abort(true)
		p.container.Wait()
		p.container, p.overall = nil, nil
	}
	for _, message := range p.caseMessages {
		fmt.Fprintln(p.out, message)
	}
	p.caseMessages = nil
}

func (p *evaluationProgress) Close(err error) {
	if !p.started || p.finished || p.mode == "off" {
		return
	}
	if p.active != nil && p.active.bar != nil {
		p.active.state.Store(testProgressState{activity: "STOPPED", status: evaluation.NotRun, duration: time.Since(p.active.startedAt)})
		p.active.bar.Abort(false)
	}
	if p.checks != nil {
		p.checks.Abort(false)
	}
	p.finishCase()
	if err != nil {
		fmt.Fprintf(p.out, "\nStopped: %s\n", progressText(err.Error()))
	}
}

func (p *evaluationProgress) Diagnostics(report evaluation.Report) {
	if p.mode == "off" {
		return
	}
	for _, checks := range [][]evaluation.Check{report.Relations, report.Database, report.RunChecks} {
		for _, check := range checks {
			if check.Status == evaluation.Fail {
				fmt.Fprintf(p.out, "  FAIL %s: %s\n", progressText(check.Name), progressText(check.Actual))
			}
		}
	}
	regressions := 0
	for _, difference := range report.Differences {
		if !difference.Regression {
			continue
		}
		regressions++
		if regressions <= 5 {
			fmt.Fprintf(p.out, "  FAIL baseline %s/%s #%d: %s\n", progressText(difference.CaseID), progressText(difference.Provider), difference.Trial, progressText(strings.Join(difference.Changes, "; ")))
		}
	}
	if regressions > 5 {
		fmt.Fprintf(p.out, "  %d more baseline regressions in the saved report.\n", regressions-5)
	}
}

func (p *evaluationProgress) paint(text, color string) string {
	if !p.color {
		return text
	}
	return "\x1b[" + color + "m" + text + "\x1b[0m"
}

func progressStatusColor(status evaluation.Status) string {
	switch status {
	case evaluation.Pass:
		return "32"
	case evaluation.Fail:
		return "31"
	case evaluation.ReviewNeeded:
		return "33"
	case evaluation.Skip, evaluation.NotRun:
		return "90"
	default:
		return "36"
	}
}

func progressIcon(status evaluation.Status) string {
	switch status {
	case evaluation.Pass:
		return "✓"
	case evaluation.Fail:
		return "✗"
	case evaluation.ReviewNeeded:
		return "?"
	default:
		return "−"
	}
}

func progressDuration(duration time.Duration) string {
	if duration < time.Second {
		return fmt.Sprintf("%.2fs", duration.Seconds())
	}
	return duration.Round(100 * time.Millisecond).String()
}

func progressText(text string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, text)), " ")
}
