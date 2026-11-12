// Package tools contains small shared helpers ported from kvmd/tools.py.
package tools

import (
	"fmt"
	"reflect"
	"strings"
)

// Efmt formats an error as "Type: message", matching Python's tools.efmt().
func Efmt(err error) string {
	if err == nil {
		return "<nil>"
	}
	name := reflect.TypeOf(err).String()
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	return fmt.Sprintf("%s: %s", name, err.Error())
}

// Cmdfmt quotes a command like Python's shlex.quote + " ".join.
func Cmdfmt(cmd []string) string {
	parts := make([]string, len(cmd))
	for i, p := range cmd {
		parts[i] = shellQuote(p)
	}
	return strings.Join(parts, " ")
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	safe := true
	for _, r := range s {
		if !(r == '_' || r == '-' || r == '.' || r == '/' || r == ':' || r == '@' ||
			r == '%' || r == '+' || r == '=' || r == ',' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			safe = false
			break
		}
	}
	if safe {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// Remap linearly maps value from [inMin,inMax] to [outMin,outMax], clamped.
func Remap(value, inMin, inMax, outMin, outMax int) int {
	den := inMax - inMin
	if den == 0 {
		den = 1
	}
	result := (value-inMin)*(outMax-outMin)/den + outMin
	if result < outMin {
		return outMin
	}
	if result > outMax {
		return outMax
	}
	return result
}

// IsDict reports whether kvs is a map and every key on path leads to a map.
func IsDict(kvs any, path ...string) bool {
	cur, ok := kvs.(map[string]any)
	if !ok {
		return false
	}
	for _, key := range path {
		next, exists := cur[key]
		if !exists {
			return false
		}
		cur, ok = next.(map[string]any)
		if !ok {
			return false
		}
	}
	return true
}

// WalkDict returns the nested map at path, or an empty map if absent.
func WalkDict(kvs any, path ...string) (map[string]any, error) {
	cur, ok := kvs.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("not a dict on the top level")
	}
	for _, key := range path {
		next, exists := cur[key]
		if !exists {
			return map[string]any{}, nil
		}
		cur, ok = next.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("not a dict on the path: %s", strings.Join(path, "/"))
		}
	}
	return cur, nil
}

// BuildCmd applies remove/append modifiers the same way as kvmd.
func BuildCmd(cmd, remove, appendParts []string) []string {
	if len(cmd) < 1 {
		return cmd
	}
	out := []string{cmd[0]}
	for _, part := range cmd[1:] {
		if !contains(remove, part) {
			out = append(out, part)
		}
	}
	out = append(out, appendParts...)
	return out
}

func contains(items []string, want string) bool {
	for _, it := range items {
		if it == want {
			return true
		}
	}
	return false
}
