package config

// Merge deep-merges src into dst: maps are merged recursively, everything
// else is replaced. This matches kvmd/yamlconf/merger.py.
func Merge(dst, src map[string]any) {
	if dst == nil || src == nil {
		return
	}
	for key, sv := range src {
		if dv, ok := dst[key]; ok {
			dm, dok := dv.(map[string]any)
			sm, sok := sv.(map[string]any)
			if dok && sok {
				Merge(dm, sm)
				continue
			}
		}
		dst[key] = deepCopy(sv)
	}
}

func deepCopy(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = deepCopy(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = deepCopy(val)
		}
		return out
	default:
		return v
	}
}
