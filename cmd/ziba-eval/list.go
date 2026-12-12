package main

import (
	"bufio"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/emaori/ziba/internal/evaluation"
)

func listEvaluationCases(w io.Writer, suite evaluation.Suite) error {
	out := bufio.NewWriter(w)
	fmt.Fprintf(out, "Suite: %s\nCases: %d\n", suite.Name, len(suite.Cases))
	for _, split := range []string{"development", "heldout"} {
		var cases []evaluation.Case
		for _, c := range suite.Cases {
			if c.Split == split {
				cases = append(cases, c)
			}
		}
		if len(cases) == 0 {
			continue
		}
		heading := fmt.Sprintf("%s (%d)", strings.ToUpper(split), len(cases))
		fmt.Fprintf(out, "\n%s\n%s\n\n", heading, strings.Repeat("-", len(heading)))
		for _, c := range cases {
			fmt.Fprint(out, c.ID)
			if c.OfflineOnly {
				fmt.Fprint(out, " [offline only]")
			}
			fmt.Fprintln(out)
			writeCaseListLine(out, c.Description)
			metadata := "Rules: " + strings.Join(c.Rules, ", ")
			if len(c.Tags) > 0 {
				metadata += " | Tags: " + strings.Join(c.Tags, ", ")
			}
			writeCaseListLine(out, metadata)
			fmt.Fprintln(out)
		}
	}
	fmt.Fprintln(out, `Run selected cases: make eval ARGS="-cases ID,ID"`)
	return out.Flush()
}

func writeCaseListLine(w io.Writer, text string) {
	const indent = "  "
	const width = 80
	line := indent
	for _, word := range strings.Fields(text) {
		if len(line) > len(indent) {
			if utf8.RuneCountInString(line)+1+utf8.RuneCountInString(word) > width {
				fmt.Fprintln(w, line)
				line = indent
			} else {
				line += " "
			}
		}
		line += word
	}
	if len(line) > len(indent) {
		fmt.Fprintln(w, line)
	}
}
