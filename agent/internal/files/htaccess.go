package files

import (
	"regexp"
	"slices"
	"strings"
)

// A website moved from a server that ran PHP inside Apache (mod_php, or
// LiteSpeed) may set PHP's settings in .htaccess with php_value and
// php_flag. Here PHP runs in PHP-FPM, where Apache does not know those
// directives and answers every request below that .htaccess with an error
// 500. So an import moves such settings to .user.ini in the same folder,
// which PHP-FPM reads for the scripts there and below, and comments the
// lines out. Lines inside <IfModule> of a PHP module (mod_php7.c,
// php_module, lsapi_module...) stay as they are: Apache skips what is in
// them when that module is not loaded. A setting that cannot be written
// to .user.ini as it was meant goes inside <IfModule mod_php.c> instead,
// so the website works but without it.
//
// One setting is not a setting of PHP-FPM at all: engine, with which a
// folder such as uploads/ turns PHP off so uploaded scripts never run.
// Moved to .user.ini it would do nothing, so its folder refuses PHP files
// instead, as the 500 did.

var (
	htaccessPHPSetting = regexp.MustCompile(`(?i)^\s*(php_value|php_flag|php_admin_value|php_admin_flag)\s+(\S+)(?:\s+(.*?))?\s*$`)
	htaccessIfModule   = regexp.MustCompile(`(?i)^\s*<IfModule\s+(!?)\s*([^>\s]+)\s*>`)
	htaccessEndModule  = regexp.MustCompile(`(?i)^\s*</IfModule\s*>`)
	iniSettingName     = regexp.MustCompile(`^[A-Za-z0-9_.]{1,100}$`)
	// iniPlainValue is a value .user.ini reads as it is, without quotes.
	iniPlainValue = regexp.MustCompile(`^[A-Za-z0-9._:/@+-]+$`)
)

// htaccessPHPOff refuses the PHP files of a folder, for an .htaccess that
// turned PHP off there.
const htaccessPHPOff = `<FilesMatch "(?i)\.(php[0-9]?|phtml|phar)$">` + "\n" + `    Require all denied` + "\n" + `</FilesMatch>`

// htaccessRewrite is an .htaccess with its PHP settings taken care of: the
// new content, the lines for .user.ini, the names of the settings that
// moved there or went inside <IfModule mod_php.c>, and whether PHP files
// are refused now, for a php_flag engine off.
type htaccessRewrite struct {
	content []byte
	ini     []string
	moved   []string
	guarded []string
	phpOff  bool
}

func (r htaccessRewrite) changed() bool {
	return len(r.moved) > 0 || len(r.guarded) > 0 || r.phpOff
}

// rewriteHtaccess takes care of the PHP settings of an .htaccess that
// Apache refuses without mod_php. At most room settings move to .user.ini;
// the others go inside <IfModule mod_php.c>.
func rewriteHtaccess(data []byte, room int) htaccessRewrite {
	var (
		rewrite htaccessRewrite
		out     strings.Builder
		guards  []bool
	)

	for raw := range strings.SplitAfterSeq(string(data), "\n") {
		line := strings.TrimRight(raw, "\r\n")
		ending := raw[len(line):]

		if module := htaccessIfModule.FindStringSubmatch(line); module != nil {
			guards = append(guards, module[1] == "" && phpModule(module[2]))
		} else if htaccessEndModule.MatchString(line) && len(guards) > 0 {
			guards = guards[:len(guards)-1]
		} else if setting := htaccessPHPSetting.FindStringSubmatch(line); setting != nil && !slices.Contains(guards, true) {
			newline := ending
			if newline == "" {
				newline = "\n"
			}

			name := setting[2]
			ini, ok := iniLine(strings.ToLower(setting[1]), name, setting[3])

			switch {
			case strings.EqualFold(name, "engine") && strings.HasSuffix(ini, " = Off"):
				rewrite.phpOff = true
				out.WriteString("# PHP-FPM cannot turn PHP off for a folder, so the RAYXO import refuses PHP files here instead: " + line + newline)
				out.WriteString(strings.ReplaceAll(htaccessPHPOff, "\n", newline) + ending)
			case ok && len(rewrite.ini) < room:
				rewrite.ini = append(rewrite.ini, ini)
				rewrite.moved = append(rewrite.moved, name)
				out.WriteString("# Moved to .user.ini by the RAYXO import: " + line + ending)
			default:
				rewrite.guarded = append(rewrite.guarded, name)
				out.WriteString("<IfModule mod_php.c>" + newline + line + newline + "</IfModule>" + ending)
			}

			continue
		}

		out.WriteString(raw)
	}

	rewrite.content = []byte(out.String())

	return rewrite
}

// phpModule reports whether the Apache module name runs PHP inside Apache
// (mod_php*, php*_module, mod_suphp) or is LiteSpeed's (lsapi), none of
// which is loaded here.
func phpModule(name string) bool {
	name = strings.ToLower(name)

	return strings.Contains(name, "php") || strings.Contains(name, "lsapi")
}

// iniLine is the .user.ini line of an .htaccess PHP setting (php_value,
// php_flag and their php_admin_ forms), or false when .user.ini cannot say
// the same: an odd name, a missing value, or one with characters a
// .user.ini would read otherwise. Flags are On or Off.
func iniLine(directive, name, value string) (string, bool) {
	value = strings.TrimSpace(value)

	if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
		value = value[1 : len(value)-1]
	}

	if !iniSettingName.MatchString(name) || value == "" {
		return "", false
	}

	if strings.HasSuffix(directive, "_flag") || strings.EqualFold(name, "engine") {
		switch strings.ToLower(value) {
		case "on", "1", "true", "yes":
			return name + " = On", true
		case "off", "0", "false", "no":
			return name + " = Off", true
		}

		return "", false
	}

	if iniPlainValue.MatchString(value) {
		return name + " = " + value, true
	}

	// In double quotes .user.ini reads a value as it is, but for ${...},
	// which it expands, and a quote or backslash, which it cannot hold.
	if strings.ContainsAny(value, "\"\\$") || strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", false
	}

	return name + ` = "` + value + `"`, true
}
