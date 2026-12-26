// Package textutil holds small string helpers shared by the HTTP layers.
package textutil

import "strings"

// FirstLine returns the first non-blank line from the given strings, truncated
// so a long subprocess error stays readable in logs and API responses.
func FirstLine(parts ...string) string {
	for _, p := range parts {
		for _, line := range strings.Split(p, "\n") {
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
			if len(line) > 300 {
				line = line[:300] + "…"
			}
			return line
		}
	}
	return ""
}
