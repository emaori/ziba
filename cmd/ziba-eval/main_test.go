package main

import (
	"errors"
	"flag"
	"testing"
)

func TestCommandEntryPoint(t *testing.T) {
	if err := run([]string{"version"}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("help: %v", err)
	}
	if err := run([]string{"-unknown-flag"}); err == nil {
		t.Fatal("unknown flag accepted")
	}
}
