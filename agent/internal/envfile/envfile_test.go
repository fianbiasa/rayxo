package envfile

import (
	"maps"
	"strings"
	"testing"
)

// parse reads an EnvironmentFile the way systemd does, so the tests can check
// what a service would get. It is a port of parse_env_file_internal in
// systemd's src/basic/env-file.c, as of v255, the version Ubuntu 24.04 ships.
func parse(content string) map[string]string {
	const (
		preKey = iota
		inKey
		preValue
		inValue
		valueEscape
		singleQuoteValue
		doubleQuoteValue
		doubleQuoteValueEscape
		inComment
		commentEscape
	)

	const (
		newline    = "\n\r"
		whitespace = " \t\n\r"
		comments   = "#;"
		needEscape = "\"\\`$"
	)

	env := map[string]string{}
	state := preKey

	var key, value []byte

	lastKeySpace, lastValueSpace := -1, -1

	push := func() {
		if lastKeySpace >= 0 {
			key = key[:lastKeySpace]
		}

		env[string(key)] = string(value)
		key, value = nil, nil
	}

	for i := range len(content) {
		c := content[i]
		in := func(set string) bool { return strings.IndexByte(set, c) >= 0 }

		switch state {
		case preKey:
			switch {
			case in(comments):
				state = inComment
			case !in(whitespace):
				state = inKey
				lastKeySpace = -1
				key = append(key, c)
			}
		case inKey:
			switch {
			case in(newline):
				state = preKey
				key = nil
			case c == '=':
				state = preValue
				lastValueSpace = -1
			default:
				if !in(whitespace) {
					lastKeySpace = -1
				} else if lastKeySpace < 0 {
					lastKeySpace = len(key)
				}

				key = append(key, c)
			}
		case preValue:
			switch {
			case in(newline):
				state = preKey
				push()
			case c == '\'':
				state = singleQuoteValue
			case c == '"':
				state = doubleQuoteValue
			case c == '\\':
				state = valueEscape
			case !in(whitespace):
				state = inValue
				value = append(value, c)
			}
		case inValue:
			switch {
			case in(newline):
				state = preKey

				if lastValueSpace >= 0 {
					value = value[:lastValueSpace]
				}

				push()
			case c == '\\':
				state = valueEscape
				lastValueSpace = -1
			default:
				if !in(whitespace) {
					lastValueSpace = -1
				} else if lastValueSpace < 0 {
					lastValueSpace = len(value)
				}

				value = append(value, c)
			}
		case valueEscape:
			// An escaped line break joins the next line on.
			state = inValue

			if !in(newline) {
				value = append(value, c)
			}
		case singleQuoteValue:
			if c == '\'' {
				state = preValue
			} else {
				value = append(value, c)
			}
		case doubleQuoteValue:
			switch c {
			case '"':
				state = preValue
			case '\\':
				state = doubleQuoteValueEscape
			default:
				value = append(value, c)
			}
		case doubleQuoteValueEscape:
			state = doubleQuoteValue

			switch {
			case in(needEscape):
				value = append(value, c)
			case c != '\n':
				value = append(value, '\\', c)
			}
		case inComment:
			switch {
			case c == '\\':
				state = commentEscape
			case in(newline):
				state = preKey
			}
		case commentEscape:
			if in(newline) {
				state = preKey
			} else {
				state = inComment
			}
		}
	}

	switch state {
	case preValue, inValue, valueEscape, singleQuoteValue, doubleQuoteValue, doubleQuoteValueEscape:
		if state == inValue && lastValueSpace >= 0 {
			value = value[:lastValueSpace]
		}

		push()
	}

	return env
}

// TestTheParserReadsLikeSystemd pins the parser to what systemd.exec(5) says
// of EnvironmentFile=: the changes to an unquoted value that Value avoids.
func TestTheParserReadsLikeSystemd(t *testing.T) {
	env := parse("# A comment.\n" +
		"TRIMMED=  a b  \n" +
		"ESCAPED=a\\b\\\\c\n" +
		"JOINED=x\\\ny\n" +
		"SINGLE='a \\b'\n" +
		"DOUBLE=\"a\\\"b\\$c\\d\"\n" +
		"INNER=a\"b'c $HOME\n" +
		"EMPTY=\n")

	want := map[string]string{
		"TRIMMED": "a b",
		"ESCAPED": `ab\c`,
		"JOINED":  "xy",
		"SINGLE":  `a \b`,
		"DOUBLE":  `a"b$c\d`,
		"INNER":   `a"b'c $HOME`,
		"EMPTY":   "",
	}

	if !maps.Equal(env, want) {
		t.Errorf("parse = %q, want %q", env, want)
	}
}

// TestValueRoundTrips writes each value the way the app managers do, with a
// variable after it, and reads the file back the way systemd does: the
// service gets the value unchanged, and the variable after it is still there.
func TestValueRoundTrips(t *testing.T) {
	values := []string{
		"",
		"secret",
		"postgres://user:p@ss@127.0.0.1:5432/db?sslmode=disable",
		`"quoted"`,
		`'single'`,
		`"unterminated`,
		`'unterminated`,
		`mid"dle and mid'dle`,
		`pa\ss`,
		`ends in a backslash\`,
		`\\server\share`,
		"$HOME ${PATH} $(id)",
		"`id`",
		"  both ends  ",
		"\tleading tab",
		"trailing tab\t",
		"inner  spaces",
		"#not-a-comment",
		";not-a-comment",
		"a=b=c",
		"line one\nline two",
		"carriage\rreturn",
		"ünïcödé ✓",
		` "q" 'a' \b $HOME ${PATH} ` + "`id` ",
	}

	for _, value := range values {
		env := parse("# Written by rayxod.\nKEY=" + Value(value) + "\nNEXT=after\n")

		if got := env["KEY"]; got != value {
			t.Errorf("Value(%q) = %s, which systemd reads as %q", value, Value(value), got)
		}

		if got := env["NEXT"]; got != "after" {
			t.Errorf("Value(%q) = %s changes the variable after it to %q", value, Value(value), got)
		}
	}
}

// TestValueLeavesWhatSystemdReadsUnchanged keeps the values apps usually set
// unquoted, so the env files of apps that already run stay the same.
func TestValueLeavesWhatSystemdReadsUnchanged(t *testing.T) {
	for _, value := range []string{"", "production", "postgres://u:p@127.0.0.1/db", "base64:k3y+/=", `it's "fine"`, "$HOME", "#x", "a b"} {
		if got := Value(value); got != value {
			t.Errorf("Value(%q) = %s, want it unquoted", value, got)
		}
	}
}

func TestValueQuotesWhatSystemdWouldChange(t *testing.T) {
	for value, want := range map[string]string{
		`pa\ss`:     `"pa\\ss"`,
		" lead":     `" lead"`,
		"trail ":    `"trail "`,
		"\tx":       "\"\tx\"",
		`"x"`:       `"\"x\""`,
		"'x'":       `"'x'"`,
		"a\\ $b`c`": "\"a\\\\ \\$b\\`c\\`\"",
	} {
		if got := Value(value); got != want {
			t.Errorf("Value(%q) = %s, want %s", value, got, want)
		}
	}
}
