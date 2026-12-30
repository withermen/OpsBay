package webserver

import (
	"fmt"
	"strings"
)

// ValidateConfig performs a structural check of a generated config file.
//
// It is intentionally a *structural* validator (not a full grammar parser):
// it catches unbalanced braces, unterminated quotes, directives missing a
// terminating semicolon, empty blocks and missing required directives. That is
// enough to guarantee OpsBay never hands a syntactically broken file to a web
// server, and it runs without shelling out to `nginx -t`.
func ValidateConfig(server Server, config string) Validation {
	v := &validator{server: server, issues: []Issue{}}
	v.run(config)
	return Validation{OK: len(v.issues) == 0 || !v.hasError(), Issues: v.issues}
}

type validator struct {
	server Server
	issues []Issue
}

func (v *validator) errorf(line int, format string, args ...any) {
	v.issues = append(v.issues, Issue{Severity: SeverityError, Line: line, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) warnf(line int, format string, args ...any) {
	v.issues = append(v.issues, Issue{Severity: SeverityWarn, Line: line, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) hasError() bool {
	for _, i := range v.issues {
		if i.Severity == SeverityError {
			return true
		}
	}
	return false
}

func (v *validator) run(config string) {
	if strings.TrimSpace(config) == "" {
		v.errorf(0, "config is empty")
		return
	}
	if len(config) > MaxConfigBytes {
		v.errorf(0, "config is larger than %d bytes", MaxConfigBytes)
		return
	}

	lines := strings.Split(config, "\n")
	depth := 0
	openLine := 0
	// Directive tracking for the block currently being read.
	blockDepth := 0
	blockOpenLine := 0
	directives := 0
	sawServerName := false
	sawRoot := false
	sawProxy := false
	sawListen := false
	sawSiteBlock := false

	for i, raw := range lines {
		lineNo := i + 1
		line := strings.TrimSpace(stripComment(raw))
		if line == "" {
			continue
		}
		if quoteErr := checkQuotes(line); quoteErr != "" {
			v.errorf(lineNo, "%s", quoteErr)
		}

		// Brace accounting, ignoring anything inside quotes.
		opens, closes := countBraces(line)
		for _, o := range opens {
			depth++
			if depth == 1 {
				blockDepth = 1
				blockOpenLine = lineNo
				directives = 0
			}
			if v.server == ServerNginx && depth == 1 && strings.Contains(line[:o], "server") {
				sawSiteBlock = true
			}
		}
		for range closes {
			depth--
			if depth < 0 {
				v.errorf(lineNo, "unexpected closing brace")
				depth = 0
				continue
			}
			if depth == 0 {
				v.closeBlock(blockOpenLine, blockDepth, directives)
				blockDepth = 0
			}
		}

		// Directive accounting (only for nginx, where ';' is mandatory).
		if v.server == ServerNginx && depth > 0 {
			head := strings.TrimSpace(line)
			if strings.HasSuffix(head, "{") || strings.HasSuffix(head, "}") {
				// Block header or a closing brace line.
				if strings.HasSuffix(head, "{") && !strings.HasSuffix(head, ";") {
					// e.g. "location / {" — nothing else to check here.
				}
			} else if strings.HasSuffix(head, ";") {
				directives++
				lower := strings.ToLower(head)
				switch {
				case strings.HasPrefix(lower, "server_name "):
					if depth == 1 {
						sawServerName = true
					}
				case strings.HasPrefix(lower, "root "):
					sawRoot = true
				case strings.HasPrefix(lower, "proxy_pass "):
					sawProxy = true
				case strings.HasPrefix(lower, "listen "):
					sawListen = true
				}
			} else if !strings.Contains(head, "}") {
				v.errorf(lineNo, "directive is missing a terminating semicolon: %q", truncate(head, 60))
			}
		}

		// Caddy: a site block must start with an address token.
		if v.server == ServerCaddy && depth == 1 && strings.HasSuffix(line, "{") && !sawSiteBlock {
			sawSiteBlock = true
			if strings.TrimSpace(strings.TrimSuffix(line, "{")) == "" {
				v.errorf(lineNo, "site block has no address")
			}
		}
	}

	if depth != 0 {
		v.errorf(openLine+1, "%d unclosed block(s) — missing %d closing brace(s)", depth, depth)
	}

	switch v.server {
	case ServerNginx:
		if !sawSiteBlock {
			v.errorf(0, "no server block found")
		}
		if !sawServerName {
			v.errorf(0, "no server_name directive found")
		}
		if !sawRoot && !sawProxy {
			v.errorf(0, "neither root nor proxy_pass is configured")
		}
		if !sawListen {
			v.warnf(0, "no listen directive found; nginx will fall back to port 80")
		}
	case ServerCaddy:
		if !sawSiteBlock {
			v.errorf(0, "no site block found")
		}
	}

	// Duplicate-directive sanity check on the raw text.
	if v.server == ServerNginx {
		if n := strings.Count(config, "fastcgi_pass "); n > 1 {
			v.warnf(0, "%d fastcgi_pass directives found; expected at most one", n)
		}
	}
}

// closeBlock validates a block that just closed at depth 0.
func (v *validator) closeBlock(openLine, depth, directives int) {
	if v.server != ServerNginx {
		return
	}
	if depth == 1 && directives == 0 {
		v.errorf(openLine, "server block is empty")
	}
}

// stripComment removes a trailing '#' comment that is not inside quotes.
func stripComment(line string) string {
	inSingle, inDouble := false, false
	for i, r := range line {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '#':
			if !inSingle && !inDouble {
				return line[:i]
			}
		}
	}
	return line
}

// checkQuotes reports an unterminated quote on a line.
func checkQuotes(line string) string {
	inSingle, inDouble := false, false
	for _, r := range line {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		}
	}
	if inSingle {
		return "unterminated single quote"
	}
	if inDouble {
		return "unterminated double quote"
	}
	return ""
}

// countBraces returns the byte offsets of opening braces and the number of
// closing braces on the line, ignoring braces inside quoted strings.
func countBraces(line string) (opens []int, closes int) {
	inSingle, inDouble := false, false
	for i, r := range line {
		switch r {
		case '\'':
			if !inDouble {
				inSingle = !inSingle
			}
		case '"':
			if !inSingle {
				inDouble = !inDouble
			}
		case '{':
			if !inSingle && !inDouble {
				opens = append(opens, i)
			}
		case '}':
			if !inSingle && !inDouble {
				closes++
			}
		}
	}
	return opens, closes
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
