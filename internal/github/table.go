package github

import (
	"fmt"
	"io"
	"strings"
)

// writeMarkdownTable writes rows (the first is the header) as a pipe table
// with padded columns, which stays aligned in a terminal and pastes cleanly
// into a PR or Slack. For plain tables use text/tabwriter instead.
func writeMarkdownTable(w io.Writer, rows [][]string) {
	widths := make([]int, len(rows[0]))
	for _, r := range rows {
		for i, c := range r {
			widths[i] = max(widths[i], displayWidth(c), 3)
		}
	}
	line := func(r []string) {
		var b strings.Builder
		for i, c := range r {
			fmt.Fprintf(&b, "| %s%s ", c, strings.Repeat(" ", widths[i]-displayWidth(c)))
		}
		fmt.Fprintln(w, b.String()+"|")
	}

	line(rows[0])
	sep := make([]string, len(widths))
	for i, n := range widths {
		sep[i] = strings.Repeat("-", n)
	}
	line(sep)
	for _, r := range rows[1:] {
		line(r)
	}
}

// displayWidth is the number of terminal columns s takes. It assumes that
// every rune from U+2300 up is a single-codepoint wide emoji, which holds for
// the status icons this program prints. text/tabwriter counts each rune as one
// column, so it cannot align emoji.
func displayWidth(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x2300 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
