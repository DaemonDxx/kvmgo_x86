// Package override implements the kvmd-override companion command.
package override

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/config"
	"github.com/pikvm/pikvmgo/internal/tools"
)

// Run executes kvmd-override and returns a process exit code.
func Run(args []string) int {
	return run(args, os.Stdout, os.Stderr)
}

func run(args []string, stdout, stderr io.Writer) int {
	cf := common.NewConfigFlags()
	fs := flag.NewFlagSet("kvmd-override", flag.ContinueOnError)
	fs.SetOutput(stderr)
	common.AddConfigFlags(fs, cf)
	setFlag := false
	fs.BoolVar(&setFlag, "s", false, "Validate and write override values")
	fs.BoolVar(&setFlag, "set", false, "Validate and write override values")
	positional, err := common.ParseFlagsAndArgs(fs, args)
	if err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	if cf.DumpConfig || cf.DumpChanges {
		cfg, err := cf.Load()
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-override:", err)
			return 1
		}
		out, err := config.Dump(cfg, cf.DumpChanges)
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-override:", err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0
	}

	if !setFlag || len(positional) == 0 {
		return 0
	}
	raw, err := buildRaw(positional)
	if err != nil {
		fmt.Fprintln(stderr, tools.Efmt(err))
		return 1
	}

	paths := cf.Paths
	if err := tools.EditFileAtomic(paths.Override, func(tmp string) error {
		doc, err := loadDoc(tmp)
		if err != nil {
			return err
		}
		if err := mergeMap(doc, raw); err != nil {
			return err
		}
		data, err := yaml.Marshal(doc)
		if err != nil {
			return err
		}
		if err := os.WriteFile(tmp, data, 0o600); err != nil {
			return err
		}
		check := common.ConfigFlags{Paths: paths}
		check.Paths.Override = tmp
		// Python validates the resulting override with load_all=True.
		if _, err := check.Load(config.LoadAll()); err != nil {
			return fmt.Errorf("The resulting override turns invalid and will be discarded:\n%s", tools.Efmt(err))
		}
		return nil
	}); err != nil {
		fmt.Fprintln(stderr, tools.Efmt(err))
		return 1
	}
	return 0
}

func buildRaw(options []string) (map[string]any, error) {
	raw := map[string]any{}
	for _, option := range options {
		key, value, ok := strings.Cut(option, "=")
		if !ok || strings.TrimSpace(key) == "" {
			return nil, fmt.Errorf("Empty option key (required 'key=value' instead of %q)", option)
		}

		path := splitPath(key)
		if len(path) == 0 {
			return nil, fmt.Errorf("Writing to the root is not supported")
		}
		parsed, err := parseValue(value)
		if err != nil {
			return nil, err
		}

		sub := raw
		for _, part := range path[:len(path)-1] {
			next, ok := sub[part].(map[string]any)
			if !ok {
				next = map[string]any{}
				sub[part] = next
			}
			sub = next
		}
		sub[path[len(path)-1]] = parsed
	}
	return raw, nil
}

func splitPath(key string) []string {
	parts := strings.Split(key, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseValue(value string) (any, error) {
	value = strings.TrimSpace(value)
	if !isDigits(value) && value != "true" && value != "false" && value != "null" &&
		!strings.HasPrefix(value, "{") && !strings.HasPrefix(value, "[") &&
		!strings.HasPrefix(value, `"`) {
		value = `"` + value + `"`
	}
	var out any
	if err := json.Unmarshal([]byte(value), &out); err != nil {
		return nil, err
	}
	return out, nil
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if !unicode.IsDigit(char) {
			return false
		}
	}
	return true
}

func loadDoc(path string) (*yaml.Node, error) {
	data, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return newDocument(), nil
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == yaml.DocumentNode {
		if len(doc.Content) == 0 {
			return newDocument(), nil
		}
		if doc.Content[0].Kind != yaml.MappingNode {
			return nil, fmt.Errorf("The root in %q should be a dictionary", path)
		}
		return &doc, nil
	}
	if doc.Kind == yaml.MappingNode {
		return &yaml.Node{
			Kind:    yaml.DocumentNode,
			Content: []*yaml.Node{&doc},
		}, nil
	}
	if doc.Kind == 0 {
		return newDocument(), nil
	}
	return nil, fmt.Errorf("The root in %q should be a dictionary", path)
}

func newDocument() *yaml.Node {
	return &yaml.Node{
		Kind: yaml.DocumentNode,
		Content: []*yaml.Node{{
			Kind: yaml.MappingNode,
			Tag:  "!!map",
		}},
	}
}

func mergeMap(doc *yaml.Node, raw map[string]any) error {
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return fmt.Errorf("invalid YAML document")
	}
	if doc.Content[0].Kind != yaml.MappingNode {
		return fmt.Errorf("The root in override should be a dictionary")
	}
	keys := make([]string, 0, len(raw))
	for key := range raw {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if err := mergeKey(doc.Content[0], key, raw[key]); err != nil {
			return err
		}
	}
	return nil
}

func mergeKey(mapping *yaml.Node, key string, value any) error {
	index := findKey(mapping, key)
	if sub, ok := value.(map[string]any); ok {
		if index >= 0 && mapping.Content[index+1].Kind == yaml.MappingNode {
			keys := make([]string, 0, len(sub))
			for k := range sub {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if err := mergeKey(mapping.Content[index+1], k, sub[k]); err != nil {
					return err
				}
			}
			return nil
		}
		child := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		keys := make([]string, 0, len(sub))
		for k := range sub {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if err := mergeKey(child, k, sub[k]); err != nil {
				return err
			}
		}
		return putValue(mapping, index, key, child)
	}

	node := &yaml.Node{}
	if err := node.Encode(value); err != nil {
		return err
	}
	return putValue(mapping, index, key, node)
}

func findKey(mapping *yaml.Node, key string) int {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return i
		}
	}
	return -1
}

func putValue(mapping *yaml.Node, index int, key string, value *yaml.Node) error {
	if index >= 0 {
		mapping.Content[index+1] = value
		return nil
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
	return nil
}
