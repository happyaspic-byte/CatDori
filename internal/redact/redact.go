// Package redact reduces accidental exposure in persisted chat, logs and alerts.
// It is not a substitute for keeping secrets out of prompts.
package redact

import (
	"regexp"
	"strings"
)

var (
	secrets     = regexp.MustCompile(`(?i)\b(?:gh[pousr]_[a-z0-9_]{16,}|github_pat_[a-z0-9_]{16,}|sk-[a-z0-9_-]{12,}|xox[a-z]-[a-z0-9-]{12,}|[0-9]{6,}:[a-z0-9_-]{24,}|(?:bearer|basic)\s+[^\s,;"]+)`)
	assignments = regexp.MustCompile(`(?i)(\b[\w.-]*(?:api[_-]?key|pass(?:word|wd)|token|secret|authorization|cookie|credential)["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&]+)`)
	urls        = regexp.MustCompile(`(https?://)[^\s/@]+@`)
	private     = regexp.MustCompile(`(?s)-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----.*?(?:-----END [A-Z0-9 ]*PRIVATE KEY-----|$)`)
)

func Text(s string) string {
	if s == "" {
		return s
	}
	s = strings.ToValidUTF8(s, "�")
	s = urls.ReplaceAllString(s, "${1}[redacted]@")
	s = private.ReplaceAllString(s, "[redacted]")
	s = secrets.ReplaceAllString(s, "[redacted]")
	return assignments.ReplaceAllString(s, "${1}[redacted]")
}
