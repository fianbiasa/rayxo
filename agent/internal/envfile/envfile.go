// Package envfile writes the values of a systemd EnvironmentFile, so that a
// service gets each one exactly as it was given.
package envfile

import "strings"

// escaper escapes the four characters systemd unescapes inside a
// double-quoted value: \ " ` and $.
var escaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)

// Value returns value as it goes after KEY= in an EnvironmentFile, so the
// service gets it exactly (systemd.exec(5), EnvironmentFile=).
//
// Unquoted, systemd reads a value as shell-like text:
//   - it drops a backslash and keeps the character after it;
//   - it joins the next line onto a value that ends in one;
//   - it trims spaces and tabs at both ends;
//   - it reads a value that starts with a quote as a quoted string.
//
// Such a value is double-quoted, with those four characters escaped. Every
// other value, such as a URL, a key or a $ that is not a variable, systemd
// reads unchanged, so it stays unquoted. The env files of apps that already
// run then stay the same, and updating RAYXO does not restart those apps.
//
// value must not hold a NUL byte, which no EnvironmentFile can carry.
func Value(value string) string {
	if !needsQuotes(value) {
		return value
	}

	return `"` + escaper.Replace(value) + `"`
}

// needsQuotes reports whether systemd would read value differently unquoted.
func needsQuotes(value string) bool {
	if value == "" {
		return false
	}

	if strings.ContainsAny(value, "\\\n\r") {
		return true
	}

	switch value[0] {
	case '"', '\'', ' ', '\t':
		return true
	}

	last := value[len(value)-1]

	return last == ' ' || last == '\t'
}
