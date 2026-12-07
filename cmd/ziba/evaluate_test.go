package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestEvaluateDoesNotUseProductionSetup(t *testing.T) {
	t.Setenv("ZIBA_DATABASE_URL", "not a database URL")
	t.Setenv("OPENAI_API_KEY", "configured-but-never-used")
	out := filepath.Join(t.TempDir(), "offline")
	if err := evaluateCmd(context.Background(), []string{"-cases", "threshold-equal,threshold-below", "-out", out}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report.json", "report.md", "feedback.json"} {
		if _, err := os.Stat(filepath.Join(out, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := evaluateCmd(context.Background(), []string{"-mode", "live", "-providers", "openai"}); err == nil {
		t.Fatal("paid mode was not guarded")
	}
	if err := evaluateCmd(context.Background(), []string{"-cases", "absent"}); err == nil {
		t.Fatal("misspelled selection succeeded")
	}
	if err := evaluateCmd(context.Background(), []string{"-mode", "replay", "-replay", filepath.Join(out, "report.json"), "-out", filepath.Join(t.TempDir(), "replay")}); err != nil {
		t.Fatal(err)
	}
}
