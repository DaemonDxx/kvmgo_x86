// Package validators is the Go port of kvmd/validators/*.
package validators

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Coercer validates and normalizes a raw config/API value.
type Coercer = func(any) (any, error)

// Error is a validation error.
type Error struct{ Msg string }

func (e *Error) Error() string { return e.Msg }

// ErrorName matches the Python ValidatorError class name.
func (e *Error) ErrorName() string { return "ValidatorError" }

// RaiseError builds a validation error like Python's raise_error().
func RaiseError(arg any, name string) error {
	return &Error{Msg: fmt.Sprintf("The argument %q is not a valid %s", fmt.Sprintf("%v", arg), name)}
}

func raiseErrorHidden(name string) error {
	return &Error{Msg: fmt.Sprintf("The argument is not a valid %s", name)}
}

func anyToString(v any) (string, error) {
	if v == nil {
		return "", &Error{Msg: "None argument"}
	}
	return fmt.Sprintf("%v", v), nil
}

func strippedString(v any) (string, error) {
	s, err := anyToString(v)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(s), nil
}

// StrippedString is valid_stripped_string.
func StrippedString(arg any) (any, error) {
	s, err := strippedString(arg)
	if err != nil {
		return nil, &Error{Msg: "None argument is not a valid stripped string"}
	}
	return s, nil
}

// StrippedStringNotEmpty is valid_stripped_string_not_empty.
func StrippedStringNotEmpty(arg any) (any, error) {
	if arg == nil {
		return nil, &Error{Msg: "None argument is not a valid not empty stripped string"}
	}
	s := strings.TrimSpace(fmt.Sprintf("%v", arg))
	if s == "" {
		return nil, &Error{Msg: "The argument is not a valid not empty stripped string"}
	}
	return s, nil
}

// Bool is valid_bool.
func Bool(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, &Error{Msg: "The argument is not a valid bool"}
	}
	switch strings.ToLower(s.(string)) {
	case "1", "true", "yes":
		return true, nil
	case "0", "false", "no":
		return false, nil
	}
	return nil, &Error{Msg: "The argument is not a valid bool"}
}

func number(arg any, min, max *float64, isInt bool) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, err
	}
	str := s.(string)
	if isInt {
		var n int64
		var perr error
		if strings.HasPrefix(str, "0x") || strings.HasPrefix(str, "0X") {
			n, perr = strconv.ParseInt(str[2:], 16, 64)
		} else {
			n, perr = strconv.ParseInt(str, 10, 64)
		}
		if perr != nil {
			return nil, RaiseError(arg, "int")
		}
		f := float64(n)
		if min != nil && f < *min {
			return nil, &Error{Msg: fmt.Sprintf("The argument '%d' must be greater or equal than %v", n, *min)}
		}
		if max != nil && f > *max {
			return nil, &Error{Msg: fmt.Sprintf("The argument '%d' must be lesser or equal then %v", n, *max)}
		}
		return int(n), nil
	}
	f, perr := strconv.ParseFloat(str, 64)
	if perr != nil {
		return nil, RaiseError(arg, "float")
	}
	if min != nil && f < *min {
		return nil, &Error{Msg: fmt.Sprintf("The argument '%v' must be greater or equal than %v", f, *min)}
	}
	if max != nil && f > *max {
		return nil, &Error{Msg: fmt.Sprintf("The argument '%v' must be lesser or equal then %v", f, *max)}
	}
	return f, nil
}

func fptr(v float64) *float64 { return &v }

// NumberInt is valid_number(type=int) with optional bounds.
func NumberInt(min, max *float64) Coercer {
	return func(arg any) (any, error) { return number(arg, min, max, true) }
}

// NumberFloat is valid_number(type=float) with optional bounds.
func NumberFloat(min, max *float64) Coercer {
	return func(arg any) (any, error) { return number(arg, min, max, false) }
}

// IntF0 is valid_int_f0.
func IntF0(arg any) (any, error) { return number(arg, fptr(0), nil, true) }

// IntF1 is valid_int_f1.
func IntF1(arg any) (any, error) { return number(arg, fptr(1), nil, true) }

// FloatF0 is valid_float_f0.
func FloatF0(arg any) (any, error) { return number(arg, fptr(0), nil, false) }

// FloatF01 is valid_float_f01.
func FloatF01(arg any) (any, error) { return number(arg, fptr(0.1), nil, false) }

var splitRe = regexp.MustCompile(`[,\t ]+`)

func stringList(arg any, delim *regexp.Regexp, sub Coercer) ([]any, error) {
	var raw []any
	switch v := arg.(type) {
	case []any:
		raw = v
	case []string:
		raw = make([]any, len(v))
		for i, s := range v {
			raw[i] = s
		}
	default:
		s, err := StrippedStringNotEmpty(arg)
		if err != nil {
			return nil, &Error{Msg: "The argument is not a valid string list"}
		}
		parts := delim.Split(s.(string), -1)
		raw = make([]any, 0, len(parts))
		for _, p := range parts {
			if p != "" {
				raw = append(raw, p)
			}
		}
	}
	out := make([]any, 0, len(raw))
	for _, item := range raw {
		if sub == nil {
			s, err := StrippedString(item)
			if err != nil {
				return nil, &Error{Msg: "Failed sub-validator on one of the item"}
			}
			out = append(out, s)
			continue
		}
		val, err := sub(item)
		if err != nil {
			return nil, &Error{Msg: "Failed sub-validator on one of the item"}
		}
		out = append(out, val)
	}
	return out, nil
}

// StringList is valid_string_list.
func StringList(arg any) (any, error) { return stringList(arg, splitRe, nil) }

// StringListWith is valid_string_list with a custom sub-validator.
func StringListWith(sub Coercer) Coercer {
	return func(arg any) (any, error) { return stringList(arg, splitRe, sub) }
}

func checkStringInList(arg any, name string, variants []string, lower bool) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, &Error{Msg: fmt.Sprintf("The argument is not a valid %s", name)}
	}
	val := s.(string)
	if lower {
		val = strings.ToLower(val)
	}
	for _, v := range variants {
		if v == val {
			return val, nil
		}
	}
	return nil, RaiseError(arg, name)
}

// StringInList returns a validator restricted to the given variants.
func StringInList(name string, variants []string) Coercer {
	return func(arg any) (any, error) { return checkStringInList(arg, name, variants, true) }
}

func checkReMatch(arg any, name, pattern string, strip, hide, ignoreCase bool) (any, error) {
	s, err := anyToString(arg)
	if err != nil {
		return nil, &Error{Msg: fmt.Sprintf("None argument is not a valid %s", name)}
	}
	if strip {
		s = strings.TrimSpace(s)
	}
	prefix := ""
	if ignoreCase {
		prefix = "(?i)"
	}
	re := regexp.MustCompile(prefix + pattern)
	if !re.MatchString(s) {
		if hide {
			return nil, raiseErrorHidden(name)
		}
		return nil, RaiseError(arg, name)
	}
	return s, nil
}

// --- absolute paths / os ---

func absPath(arg any) (string, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return "", err
	}
	p := filepath.Clean(s.(string))
	if !filepath.IsAbs(p) {
		return "", RaiseError(arg, "absolute path")
	}
	return p, nil
}

// AbsPath is valid_abs_path (normalizes, requires absolute).
func AbsPath(arg any) (any, error) { return absPath(arg) }

func absPathType(arg any, mode os.FileMode, kind string) (any, error) {
	p, err := absPath(arg)
	if err != nil {
		return nil, err
	}
	st, err := os.Stat(p)
	if err != nil {
		return nil, RaiseError(arg, "absolute path to existent "+kind)
	}
	ok := false
	switch kind {
	case "file":
		ok = st.Mode().IsRegular()
	case "dir":
		ok = st.IsDir()
	default:
		ok = st.Mode()&mode == mode
	}
	if !ok {
		return nil, RaiseError(arg, "absolute path to existent "+kind)
	}
	return p, nil
}

// AbsFile is valid_abs_file.
func AbsFile(arg any) (any, error) { return absPathType(arg, 0, "file") }

// AbsDir is valid_abs_dir.
func AbsDir(arg any) (any, error) { return absPathType(arg, 0, "dir") }

// PrintableFilename is valid_printable_filename.
func PrintableFilename(arg any) (any, error) {
	s, err := StrippedStringNotEmpty(arg)
	if err != nil {
		return nil, err
	}
	name := s.(string)
	if strings.Contains(name, "/") || strings.ContainsRune(name, 0) ||
		strings.HasPrefix(name, ".") || name == "lost+found" {
		return nil, RaiseError(arg, "printable filename")
	}
	return filterPrintable(name, "_", 255), nil
}

func filterPrintable(s, replace string, limit int) string {
	if len(s) > limit {
		s = s[:limit]
	}
	var b strings.Builder
	for _, r := range s {
		if unicode.IsPrint(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(replace)
		}
	}
	return b.String()
}

// UnixMode is valid_unix_mode.
func UnixMode(arg any) (any, error) { return number(arg, fptr(0), nil, true) }

var optionsRe = regexp.MustCompile(`[,\t]+`)

// Options is valid_options.
func Options(arg any) (any, error) { return stringList(arg, optionsRe, nil) }

// Command is valid_command.
func Command(arg any) (any, error) {
	items, err := stringList(arg, optionsRe, nil)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, RaiseError(arg, "command")
	}
	if _, err := absPath(items[0]); err != nil {
		return nil, RaiseError(arg, "command entry point")
	}
	return items, nil
}

// --- auth ---

var userRe = regexp.MustCompile(`^[a-z_]([a-z0-9@._-]*[a-z0-9_-])?$`)

// User is valid_user.
func User(arg any) (any, error) {
	return checkReMatch(arg, "username characters", `^[a-z_]([a-z0-9@._-]*[a-z0-9_-])?$`, true, false, false)
}

// UsersList is valid_users_list.
func UsersList(arg any) (any, error) { return stringList(arg, splitRe, User) }

// Passwd is valid_passwd.
func Passwd(arg any) (any, error) {
	return checkReMatch(arg, "passwd characters", `^[\x20-\x7e]*\z`, false, true, false)
}

// Expire is valid_expire.
func Expire(arg any) (any, error) { return number(arg, fptr(0), nil, true) }

var tokenRe = regexp.MustCompile(`^[0-9a-f]{64}$`)

// AuthToken is valid_auth_token.
func AuthToken(arg any) (any, error) {
	return checkReMatch(arg, "auth token", tokenRe.String(), true, true, false)
}
