package config

import (
	"fmt"
	"reflect"

	"gopkg.in/yaml.v3"
)

// ToMap converts a section back into a plain nested map.
func (s *Section) ToMap() map[string]any {
	out := make(map[string]any, len(s.values))
	for _, key := range s.order {
		if sub, ok := s.values[key].(*Section); ok {
			out[key] = sub.ToMap()
		} else {
			out[key] = s.values[key]
		}
	}
	return out
}

// ToChangedMap returns only values that differ from their schema defaults.
func (s *Section) ToChangedMap() map[string]any {
	out := make(map[string]any)
	for _, key := range s.order {
		if sub, ok := s.values[key].(*Section); ok {
			changed := sub.ToChangedMap()
			if len(changed) > 0 {
				out[key] = changed
			}
			continue
		}
		opt := s.options[key]
		if !valuesEqual(s.values[key], opt.Default) {
			out[key] = s.values[key]
		}
	}
	return out
}

// valuesEqual compares a resolved value with a schema default, tolerating the
// common representation differences (e.g. []string vs []any).
func valuesEqual(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
}

// Dump renders the configuration as YAML.
func Dump(s *Section, onlyChanged bool) (string, error) {
	var data any
	if onlyChanged {
		data = s.ToChangedMap()
	} else {
		data = s.ToMap()
	}
	out, err := yaml.Marshal(data)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
