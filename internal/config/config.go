// Package config is the Go reimplementation of kvmd/yamlconf.
package config

import (
	"fmt"
	"reflect"
	"sort"
)

// Hint controls how a value is rendered by the dumper.
type Hint int

const (
	HintNone Hint = iota
	HintHex
	HintOct
	HintInlinedItems
)

// Coercer validates and normalizes a raw value.
type Coercer = func(any) (any, error)

// Option describes a single configuration leaf.
type Option struct {
	Default    any
	Type       Coercer
	IfNone     any
	IfNoneSet  bool
	IfEmpty    any
	IfEmptySet bool
	UnpackAs   string
	Hint       Hint
}

// O is a shorthand constructor for Option.
func O(def any, typ Coercer) Option { return Option{Default: def, Type: typ} }

// U sets unpack_as.
func (o Option) U(name string) Option { o.UnpackAs = name; return o }

// H sets the dump hint.
func (o Option) H(h Hint) Option { o.Hint = h; return o }

// N sets the if_none substitution.
func (o Option) N(v any) Option { o.IfNone = v; o.IfNoneSet = true; return o }

// E sets the if_empty substitution.
func (o Option) E(v any) Option { o.IfEmpty = v; o.IfEmptySet = true; return o }

// Scheme is a nested schema: leaves are Option, nodes are Scheme.
type Scheme map[string]any

// Section is a resolved configuration node.
type Section struct {
	values  map[string]any
	options map[string]Option
	order   []string
}

func newSection() *Section {
	return &Section{values: map[string]any{}, options: map[string]Option{}}
}

func (s *Section) len() int { return len(s.values) }

// Has reports whether the section contains key.
func (s *Section) Has(key string) bool { _, ok := s.values[key]; return ok }

// Get returns the raw value for key.
func (s *Section) Get(key string) any { return s.values[key] }

// Section returns the child section for key, or nil.
func (s *Section) Section(key string) *Section {
	sub, _ := s.values[key].(*Section)
	return sub
}

// String returns a string value or "".
func (s *Section) String(key string) string {
	v, _ := s.values[key].(string)
	return v
}

// Int returns an int value or 0.
func (s *Section) Int(key string) int {
	switch v := s.values[key].(type) {
	case int:
		return v
	case int64:
		return int(v)
	case float64:
		return int(v)
	}
	return 0
}

// Float returns a float value or 0.
func (s *Section) Float(key string) float64 {
	switch v := s.values[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	}
	return 0
}

// Bool returns a bool value or false.
func (s *Section) Bool(key string) bool {
	v, _ := s.values[key].(bool)
	return v
}

// List returns a []any value or nil.
func (s *Section) List(key string) []any {
	v, _ := s.values[key].([]any)
	return v
}

// StringList returns a []string value (coercing elements) or nil.
func (s *Section) StringList(key string) []string {
	items := s.List(key)
	if items == nil {
		if ss, ok := s.values[key].([]string); ok {
			return ss
		}
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, fmt.Sprintf("%v", item))
	}
	return out
}

// Keys returns section keys in insertion order.
func (s *Section) Keys() []string { return append([]string(nil), s.order...) }

// Unpack flattens the section into a map, honoring unpack_as and ignore.
func (s *Section) Unpack(ignore ...string) map[string]any {
	skip := make(map[string]bool, len(ignore))
	for _, k := range ignore {
		skip[k] = true
	}
	out := make(map[string]any, len(s.values))
	for _, key := range s.order {
		if skip[key] {
			continue
		}
		name := key
		if opt, ok := s.options[key]; ok && opt.UnpackAs != "" {
			name = opt.UnpackAs
		}
		if sub, ok := s.values[key].(*Section); ok {
			out[name] = sub.Unpack()
		} else {
			out[name] = s.values[key]
		}
	}
	return out
}

// Make resolves main+override against scheme.
func Make(main, override map[string]any, scheme Scheme) (*Section, error) {
	return makeSection(main, override, scheme, "")
}

func makeSection(main, override map[string]any, scheme Scheme, path string) (*Section, error) {
	if main == nil {
		main = map[string]any{}
	}
	if override == nil {
		override = map[string]any{}
	}
	sec := newSection()
	for _, key := range sortedKeys(scheme) {
		switch node := scheme[key].(type) {
		case Option:
			value, opt, err := resolveOption(path, key, node, main, override)
			if err != nil {
				return nil, err
			}
			sec.values[key] = value
			sec.options[key] = opt
			sec.order = append(sec.order, key)
		case Scheme:
			mainSub, err := subMap(main, key, path, "main")
			if err != nil {
				return nil, err
			}
			ovSub, err := subMap(override, key, path, "override")
			if err != nil {
				return nil, err
			}
			sub, err := makeSection(mainSub, ovSub, node, joinPath(path, key))
			if err != nil {
				return nil, err
			}
			sec.values[key] = sub
			sec.order = append(sec.order, key)
		default:
			return nil, fmt.Errorf("incorrect scheme definition for key %q: %T", joinPath(path, key), scheme[key])
		}
	}
	return sec, nil
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "/" + key
}

// subMap returns a nested section or an empty map. A non-dict node is a
// configuration error, like Python's make_config.
func subMap(root map[string]any, key, path, source string) (map[string]any, error) {
	value, ok := root[key]
	if !ok || value == nil {
		return map[string]any{}, nil
	}
	sub, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("the node '%s' of %s must be a dictionary", joinPath(path, key), source)
	}
	return sub, nil
}

// resolveOption returns the validated value and the option with its default
// replaced by the main.yaml value. The updated option must be stored in the
// section: Python's -M dump compares values against this main-derived default,
// so options coming from main.yaml must not look "changed".
func resolveOption(path, key string, opt Option, main, override map[string]any) (any, Option, error) {
	if mv, ok := main[key]; ok && !reflect.DeepEqual(opt.Default, mv) {
		opt.Default = mv
	}
	value := opt.Default
	if ov, ok := override[key]; ok {
		value = ov
	}
	switch {
	case opt.IfNoneSet && value == nil:
		return opt.IfNone, opt, nil
	case opt.IfEmptySet && isEmpty(value):
		return opt.IfEmpty, opt, nil
	default:
		if opt.Type == nil {
			return nil, opt, fmt.Errorf("option '%s' has no validator", joinPath(path, key))
		}
		v, err := opt.Type(value)
		if err != nil {
			return nil, opt, fmt.Errorf("Invalid value %v for key '%s': %w", value, joinPath(path, key), err)
		}
		return v, opt, nil
	}
}

func isEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case int:
		return x == 0
	case int64:
		return x == 0
	case float64:
		return x == 0
	case []any:
		return len(x) == 0
	case []string:
		return len(x) == 0
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
