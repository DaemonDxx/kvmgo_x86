package config

import "fmt"

// PluginOptionsProvider returns the option schema of a plugin.
//
// It is passed in by the application to avoid an import cycle between the
// config package and the plugin packages (plugins depend on config).
type PluginOptionsProvider func(section, name string) (Scheme, error)

// LoadFlags selects the plugin sections patched by PatchDynamic. The zero
// value patches nothing, like Python's default patch_dynamic(load_*...=False).
type LoadFlags struct {
	Auth bool
	HID  bool
	ATX  bool
	MSD  bool
}

// LoadAll patches every plugin section (Python's load_all=True).
func LoadAll() LoadFlags { return LoadFlags{Auth: true, HID: true, ATX: true, MSD: true} }

// PatchDynamic mixes plugin options into a fixed config scheme according to
// kvmd.hid.type, kvmd.atx.type, kvmd.msd.type and
// kvmd.auth.{internal,external}.type. This is the corresponding part of
// Python's patch_dynamic.
//
// Only sections enabled in flags are patched, so companion tools that do not
// need a subsystem do not fail on its unknown or not-yet-implemented plugin.
//
// It returns true when the scheme was modified and therefore must be resolved
// with Make once more, matching the two-pass behaviour of the Python code.
func PatchDynamic(
	main map[string]any,
	override map[string]any,
	scheme Scheme,
	provider PluginOptionsProvider,
	flags ...LoadFlags,
) (bool, error) {

	opts := LoadAll()
	if len(flags) > 0 {
		opts = flags[0]
	}

	kvmdScheme, ok := scheme["kvmd"].(Scheme)
	if !ok {
		return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd")
	}

	raw, _ := deepCopy(main).(map[string]any)
	if raw == nil {
		raw = map[string]any{}
	}
	Merge(raw, override)

	kvmdRaw, _ := raw["kvmd"].(map[string]any)
	changed := false

	if opts.HID {
		// HID: kvmd.hid.type selects the plugin option set.
		hidScheme, ok := kvmdScheme["hid"].(Scheme)
		if !ok {
			return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.hid")
		}
		hidRaw, _ := kvmdRaw["hid"].(map[string]any)
		hidType, _ := hidRaw["type"].(string)
		if hidType != "" {
			if provider == nil {
				return false, fmt.Errorf("no plugin options provider for %q", hidType)
			}
			options, err := provider("hid", hidType)
			if err != nil {
				return false, err
			}
			for key, value := range options {
				hidScheme[key] = value
			}
			changed = true
		}
	}

	if opts.ATX {
		// ATX: kvmd.atx.type selects the plugin option set.
		atxScheme, ok := kvmdScheme["atx"].(Scheme)
		if !ok {
			return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.atx")
		}
		atxRaw, _ := kvmdRaw["atx"].(map[string]any)
		atxType, _ := atxRaw["type"].(string)
		if atxType != "" {
			if provider == nil {
				return false, fmt.Errorf("no plugin options provider for %q", atxType)
			}
			options, err := provider("atx", atxType)
			if err != nil {
				return false, err
			}
			for key, value := range options {
				atxScheme[key] = value
			}
			changed = true
		}
	}

	if opts.MSD {
		// MSD: kvmd.msd.type selects the plugin option set.
		msdScheme, ok := kvmdScheme["msd"].(Scheme)
		if !ok {
			return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.msd")
		}
		msdRaw, _ := kvmdRaw["msd"].(map[string]any)
		msdType, _ := msdRaw["type"].(string)
		if msdType != "" {
			if provider == nil {
				return false, fmt.Errorf("no plugin options provider for %q", msdType)
			}
			options, err := provider("msd", msdType)
			if err != nil {
				return false, err
			}
			for key, value := range options {
				msdScheme[key] = value
			}
			changed = true
		}
	}

	if opts.Auth {
		// Auth: internal always exists, external is optional and empty by default.
		authScheme, ok := kvmdScheme["auth"].(Scheme)
		if !ok {
			return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.auth")
		}
		authRaw, _ := kvmdRaw["auth"].(map[string]any)
		internalScheme, ok := authScheme["internal"].(Scheme)
		if !ok {
			return false, fmt.Errorf("incorrect scheme definition for key %q", "kvmd.auth.internal")
		}
		internalRaw, _ := authRaw["internal"].(map[string]any)
		internalType, _ := internalRaw["type"].(string)
		if internalType == "" {
			internalType = "htpasswd"
		}
		if provider == nil {
			return false, fmt.Errorf("no plugin options provider for %q", internalType)
		}
		internalOptions, err := provider("auth", internalType)
		if err != nil {
			return false, err
		}
		for key, value := range internalOptions {
			internalScheme[key] = value
		}
		changed = true

		externalType := ""
		if externalScheme, ok := authScheme["external"].(Scheme); ok {
			externalRaw, _ := authRaw["external"].(map[string]any)
			externalType, _ = externalRaw["type"].(string)
			if externalType != "" {
				externalOptions, err := provider("auth", externalType)
				if err != nil {
					return false, err
				}
				for key, value := range externalOptions {
					externalScheme[key] = value
				}
				changed = true
			}
		}
	}

	return changed, nil
}
