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
	out, err := yaml.Marshal(s.dumpMap(onlyChanged))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// dumpMap converts a section into a map ready for YAML marshaling, applying
// the HEX/OCT/INLINED_ITEMS hints from the schema.
func (s *Section) dumpMap(onlyChanged bool) map[string]any {
	out := make(map[string]any)
	for _, key := range s.order {
		if sub, ok := s.values[key].(*Section); ok {
			changed := sub.dumpMap(onlyChanged)
			if !onlyChanged || len(changed) > 0 {
				out[key] = changed
			}
			continue
		}
		value := s.values[key]
		opt := s.options[key]
		if onlyChanged && valuesEqual(value, opt.Default) {
			continue
		}
		out[key] = applyHint(value, opt.Hint)
	}
	return out
}

func applyHint(value any, hint Hint) any {
	switch hint {
	case HintHex:
		switch typed := value.(type) {
		case int:
			if typed > 0 {
				return hexInt(typed)
			}
		case int64:
			if typed > 0 {
				return hexInt(int(typed))
			}
		}
	case HintOct:
		switch typed := value.(type) {
		case int:
			if typed > 0 {
				return octInt(typed)
			}
		case int64:
			if typed > 0 {
				return octInt(int(typed))
			}
		}
	case HintInlinedItems:
		switch typed := value.(type) {
		case []any:
			return inlineItems(append([]any(nil), typed...))
		case []string:
			items := make(inlineItems, len(typed))
			for i, item := range typed {
				items[i] = item
			}
			return items
		}
	}
	return value
}

// hexInt renders a positive integer as 0x{HEX} while keeping the !!int tag.
type hexInt int

func (h hexInt) MarshalYAML() (any, error) {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!int",
		Value: fmt.Sprintf("0x%X", int(h)),
	}, nil
}

// octInt renders a positive integer as 0o{OCT} while keeping the !!int tag.
type octInt int

func (o octInt) MarshalYAML() (any, error) {
	return &yaml.Node{
		Kind:  yaml.ScalarNode,
		Tag:   "!!int",
		Value: fmt.Sprintf("0o%o", int(o)),
	}, nil
}

// inlineItems renders a list in YAML flow style.
type inlineItems []any

func (items inlineItems) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.SequenceNode, Style: yaml.FlowStyle}
	for _, item := range items {
		child := &yaml.Node{}
		if err := child.Encode(item); err != nil {
			return nil, err
		}
		setFlowStyle(child)
		node.Content = append(node.Content, child)
	}
	return node, nil
}

func setFlowStyle(node *yaml.Node) {
	if node.Kind == yaml.MappingNode || node.Kind == yaml.SequenceNode {
		node.Style = yaml.FlowStyle
	}
	for _, child := range node.Content {
		setFlowStyle(child)
	}
}
