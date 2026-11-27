package config

import (
	"fmt"
	"reflect"
	"strings"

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

// ToChangedMap returns only values that differ from their defaults.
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

// Dump renders the configuration as YAML. Only changed options get a
// "### Default: ..." comment, like Python's yamlconf dumper.
func Dump(s *Section, onlyChanged bool) (string, error) {
	out, err := yaml.Marshal(s.dumpNode(onlyChanged))
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// dumpNode converts a section into a YAML node tree, applying the
// HEX/OCT/INLINED_ITEMS hints from the schema and adding default comments.
func (s *Section) dumpNode(onlyChanged bool) *yaml.Node {
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, key := range s.order {
		if sub, ok := s.values[key].(*Section); ok {
			child := sub.dumpNode(onlyChanged)
			if onlyChanged && len(child.Content) == 0 {
				continue
			}
			node.Content = append(node.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
				child,
			)
			continue
		}
		value := s.values[key]
		opt := s.options[key]
		changed := !valuesEqual(value, opt.Default)
		if onlyChanged && !changed {
			continue
		}
		keyNode := &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}
		valueNode := &yaml.Node{}
		if err := valueNode.Encode(applyHint(value, opt.Hint)); err != nil {
			// Encode failures are extremely unlikely; keep the raw value.
			valueNode = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: fmt.Sprintf("%v", value)}
		}
		if changed {
			comment := defaultComment(opt.Default, opt.Hint)
			switch {
			case strings.Contains(comment, "\n"):
				keyNode.HeadComment = comment
			case valueNode.Kind != yaml.ScalarNode:
				// Like ruamel: "table: ### Default: []" before the items.
				keyNode.LineComment = comment
			default:
				valueNode.LineComment = comment
			}
		}
		node.Content = append(node.Content, keyNode, valueNode)
	}
	return node
}

// defaultComment renders Python's "### Default:" comment for an option.
func defaultComment(value any, hint Hint) string {
	data, err := yaml.Marshal(applyHint(value, hint))
	if err != nil {
		return "### Default: " + fmt.Sprintf("%v", value)
	}
	text := strings.TrimSuffix(strings.TrimSpace(string(data)), "\n...")
	text = strings.TrimSpace(text)
	if strings.Contains(text, "\n") {
		return "### Default:\n" + text
	}
	return "### Default: " + text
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

// inlineItems renders the items of a block sequence in YAML flow style, like
// Python's YamlInlinedItemsList (the sequence itself stays block style).
type inlineItems []any

func (items inlineItems) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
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
