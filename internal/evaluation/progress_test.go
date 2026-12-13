package evaluation

import (
	"context"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestProgressTracksSelectedCasesProvidersAndRepeats(t *testing.T) {
	o := offlineOptions()
	o.Cases = []string{"direct-evidence", "threshold-below"}
	o.Repeat = 2
	var events []ProgressEvent
	o.Progress = func(event ProgressEvent) { events = append(events, event) }
	r, err := Run(t.Context(), suiteForTest(t), o)
	if err != nil || r.Failed() {
		t.Fatalf("run: %v", err)
	}
	if events[0].Stage != ProgressRunStarted || events[0].Cases != 2 || events[0].Total != 8 {
		t.Fatalf("wrong plan: %+v", events[0])
	}
	var started, done []string
	stages := map[string][]ProgressStage{}
	for _, event := range events[1:] {
		if event.CaseID == "" {
			continue
		}
		if !slices.Contains(o.Cases, event.CaseID) {
			t.Fatalf("filtered case emitted progress: %+v", event)
		}
		if event.Stage == ProgressTestStarted {
			started = append(started, event.CaseID)
		}
		if event.Stage == ProgressTestDone {
			done = append(done, event.CaseID)
			if event.Status != Pass {
				t.Fatalf("wrong final status: %+v", event)
			}
		}
		if event.Provider == "openai" && event.Trial == 1 {
			stages[event.CaseID] = append(stages[event.CaseID], event.Stage)
		}
	}
	wantOrder := []string{"direct-evidence", "direct-evidence", "direct-evidence", "direct-evidence", "threshold-below", "threshold-below", "threshold-below", "threshold-below"}
	if !slices.Equal(started, wantOrder) || !slices.Equal(done, wantOrder) {
		t.Fatalf("case groups not contiguous: starts=%v finishes=%v", started, done)
	}
	wantSummary := []ProgressStage{ProgressTestStarted, ProgressAssessing, ProgressAssessed, ProgressSummarizing, ProgressSummarized, ProgressChecking, ProgressTestDone}
	wantNoSummary := []ProgressStage{ProgressTestStarted, ProgressAssessing, ProgressAssessed, ProgressChecking, ProgressTestDone}
	if !slices.Equal(stages["direct-evidence"], wantSummary) || !slices.Equal(stages["threshold-below"], wantNoSummary) {
		t.Fatalf("progress invented or omitted work: %+v", stages)
	}
	if events[len(events)-2].Stage != ProgressRunChecks || events[len(events)-1].Stage != ProgressRunDone {
		t.Fatal("run checks/final event missing")
	}
}

func TestProgressIsEmittedBeforeProviderCallsFinish(t *testing.T) {
	suite := suiteForTest(t)
	var stage ProgressStage
	var finalStatus Status
	calls := 0
	o := Options{Mode: "live", AllowLive: true, APIKey: "progress-test-key", Providers: []string{"openai"}, Cases: []string{"direct-evidence"}, Repeat: 1, FastModel: "fixture-fast", CapableModel: "fixture-capable", MaxRequests: 4, MaxTokens: 200000, MaxOutputTokens: 512}
	o.Progress = func(event ProgressEvent) {
		stage = event.Stage
		if event.Stage == ProgressRunDone {
			finalStatus = event.Status
		}
	}
	o.Transport = roundTripFunc(func(request *http.Request) (*http.Response, error) {
		want := ProgressAssessing
		if calls == 1 {
			want = ProgressSummarizing
		}
		if stage != want {
			t.Fatalf("provider call started without live progress: %s, want %s", stage, want)
		}
		_, _ = io.ReadAll(request.Body)
		status, body := envelope("openai", suite.Cases[0].Script[calls])
		calls++
		return response(request, status, body), nil
	})
	r, err := Run(t.Context(), suite, o)
	if err != nil || r.Failed() || calls != 2 || stage != ProgressRunDone || finalStatus != ReviewNeeded {
		t.Fatalf("live progress run: calls=%d stage=%s err=%v", calls, stage, err)
	}
}

func TestCancelledProgressDoesNotStartUnrunTests(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	o := offlineOptions()
	o.Cases = []string{"direct-evidence", "source-neutral"}
	started, completed := 0, 0
	var last ProgressEvent
	o.Progress = func(event ProgressEvent) {
		last = event
		if event.Stage == ProgressTestStarted {
			started++
			cancel()
		}
		if event.Stage == ProgressTestDone {
			completed++
		}
	}
	r, err := Run(ctx, suiteForTest(t), o)
	if err != nil || !r.Failed() || started != 1 || completed != 4 {
		t.Fatalf("cancellation: started=%d completed=%d err=%v", started, completed, err)
	}
	if last.Stage != ProgressRunDone || last.Status != Fail || !strings.Contains(last.Reason, "canceled") {
		t.Fatalf("cancellation was reported as success: %+v", last)
	}
}

func TestInvalidRunDoesNotStartProgress(t *testing.T) {
	o := offlineOptions()
	o.Cases = []string{"does-not-exist"}
	o.Progress = func(event ProgressEvent) { t.Fatalf("invalid run started progress: %+v", event) }
	if _, err := Run(t.Context(), suiteForTest(t), o); err == nil {
		t.Fatal("invalid selection accepted")
	}
}
