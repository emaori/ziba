package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Capture the wrapper's command and environment without invoking Go or an API.
// These checks protect the offline boundary and the local live setup workflow.
func TestMakeEvaluationTargets(t *testing.T) {
	makePath, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make unavailable")
	}
	makefile, err := os.ReadFile(filepath.Join("..", "..", "Makefile"))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, target, args, provider, mode, requests string
		loadsEnv, noEnv                              bool
	}{
		{name: "offline stays offline with live flags", target: "eval", args: "-mode live -allow-live", mode: "offline", loadsEnv: false},
		{name: "live loads configured Anthropic provider", target: "eval-live", args: "-max-requests 3 -mode offline -allow-live=false", provider: "claude", mode: "live", requests: "3", loadsEnv: true},
		{name: "live provider override", target: "eval-live", provider: "openai", mode: "live", requests: "40", loadsEnv: true},
		{name: "live uses exported settings without dotenv", target: "eval-live", provider: "openai", mode: "live", requests: "40", noEnv: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(name, content string, mode os.FileMode) {
				t.Helper()
				if err := os.WriteFile(filepath.Join(dir, name), []byte(content), mode); err != nil {
					t.Fatal(err)
				}
			}
			write("Makefile", string(makefile), 0600)
			if !test.noEnv {
				write(".env", "ZIBA_AI_PROVIDER=anthropic\nOPENAI_API_KEY=fixture-from-dotenv\nANTHROPIC_API_KEY=fixture-from-dotenv\nZIBA_FAST_MODEL=fixture-fast\nZIBA_CAPABLE_MODEL=fixture-capable\n", 0600)
			}
			write("go", `#!/bin/sh
printf '%s\n' "$@" > "$EVAL_CAPTURE_ARGS"
printf '%s\n' "${OPENAI_API_KEY:-}" "${ZIBA_FAST_MODEL:-}" > "$EVAL_CAPTURE_ENV"
`, 0700)
			cmdArgs := []string{"-s", test.target, "VERSION=test", "ARGS=" + test.args, "EVAL_PROVIDER=", "EVAL_MAX_REQUESTS=40", "EVAL_MAX_TOKENS=250000", "EVAL_MAX_OUTPUT_TOKENS=1200"}
			if test.name == "live provider override" {
				cmdArgs = append(cmdArgs, "EVAL_PROVIDER=openai")
			}
			cmd := exec.CommandContext(t.Context(), makePath, cmdArgs...)
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"), "MAKEFLAGS=", "MFLAGS=", "ZIBA_AI_PROVIDER=openai", "OPENAI_API_KEY=fixture-exported", "ANTHROPIC_API_KEY=fixture-exported", "ZIBA_FAST_MODEL=fixture-exported", "ZIBA_CAPABLE_MODEL=fixture-exported", "EVAL_CAPTURE_ARGS="+filepath.Join(dir, "args"), "EVAL_CAPTURE_ENV="+filepath.Join(dir, "env"))
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("make: %v\n%s", err, out)
			}
			data, err := os.ReadFile(filepath.Join(dir, "args"))
			if err != nil {
				t.Fatal(err)
			}
			args := strings.Split(strings.TrimSpace(string(data)), "\n")
			if len(args) < 2 || args[0] != "run" || args[1] != "./cmd/ziba-eval" {
				t.Fatalf("wrong binary: %q", args)
			}
			if lastFlag(args, "-mode") != test.mode {
				t.Fatalf("wrong mode: %q", args)
			}
			if test.mode == "live" {
				if lastFlag(args, "-providers") != test.provider || lastFlag(args, "-max-requests") != test.requests || lastFlag(args, "-max-tokens") != "250000" || lastFlag(args, "-max-output-tokens") != "1200" || args[len(args)-1] != "-allow-live" {
					t.Fatalf("wrong provider/budgets/opt-in: %q", args)
				}
			}
			env, err := os.ReadFile(filepath.Join(dir, "env"))
			if err != nil {
				t.Fatal(err)
			}
			want := "fixture-exported\nfixture-exported\n"
			if test.loadsEnv {
				want = "fixture-from-dotenv\nfixture-fast\n"
			}
			if string(env) != want {
				t.Fatalf("dotenv loading: got %q want %q", env, want)
			}
		})
	}
}

func lastFlag(args []string, name string) string {
	value := ""
	for i := 0; i < len(args); i++ {
		if args[i] == name && i+1 < len(args) {
			value = args[i+1]
		}
		if v, ok := strings.CutPrefix(args[i], name+"="); ok {
			value = v
		}
	}
	return value
}
