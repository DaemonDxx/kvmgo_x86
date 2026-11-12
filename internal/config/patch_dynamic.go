package config

import "fmt"

// PluginOptionsProvider returns the option schema of a plugin.
//
// It is passed in by the application to avoid an import cycle between the
// config package and the plugin packages (plugins depend on config).
type PluginOptionsProvider func(section, name string) (Scheme, error)

// PatchDynamic mixes plugin options into a fixed config scheme according to
// kvmd.hid.type. This is the minimal HID-only part of Python's patch_dynamic.
//
// It returns true when the scheme was modified and therefore must be resolved
// with Make once more, matching the two-pass behaviour of the Python code.
func PatchDynamic(
	main map[string]any,
	override map[string]any,
	scheme Scheme,
	provider PluginOptionsProvider,
) (bool, error) {

	kvmdScheme, ok := scheme["kvmd"].(Scheme)
	if !ok {
		return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd")
	}
	hidScheme, ok := kvmdScheme["hid"].(Scheme)
	if !ok {
		return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.hid")
	}

	raw, _ := deepCopy(main).(map[string]any)
	if raw == nil {
		raw = map[string]any{}
	}
	Merge(raw, override)

	kvmdRaw, _ := raw["kvmd"].(map[string]any)
	hidRaw, _ := kvmdRaw["hid"].(map[string]any)
	pluginType, _ := hidRaw["type"].(string)
	if pluginType == "" {
		return false, nil
	}
	if provider == nil {
		return false, fmt.Errorf("no plugin options provider for %q", pluginType)
	}

	options, err := provider("hid", pluginType)
	if err != nil {
		return false, err
	}
	for key, value := range options {
		hidScheme[key] = value
	}
	return true, nil
}
