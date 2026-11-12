package config

// PatchRaw applies the legacy configuration migrations from Python's
// patch_raw() in kvmd/apps/_scheme.py. It mutates both the main and override
// maps before they are resolved against the scheme.
func PatchRaw(raw map[string]any) {
	if raw == nil {
		return
	}

	// gpio.scheme.*.pulse: false -> {"delay": 0}
	for _, value := range walkDict(raw, "kvmd", "gpio", "scheme") {
		params, ok := value.(map[string]any)
		if !ok {
			continue
		}
		if isFalse(params["pulse"]) {
			params["pulse"] = map[string]any{"delay": 0}
		}
	}

	// Legacy otgnet: iface.ip_cmd / firewall.iptables_cmd -> commands.*
	if otgnet := walkDict(raw, "otgnet"); otgnet != nil {
		for _, item := range [][2]string{
			{"iface", "ip_cmd"},
			{"firewall", "iptables_cmd"},
		} {
			sub := dictAt(otgnet, item[0])
			if sub == nil {
				continue
			}
			value, exists := sub[item[1]]
			if !exists || !truthy(value) {
				continue
			}
			commands := ensureDict(otgnet, "commands")
			commands[item[1]] = value
			delete(sub, item[1])
		}
	}

	// Legacy otg: msd/acm/drives -> otg.devices.{msd,serial,drives}
	if otg := walkDict(raw, "otg"); otg != nil {
		for _, item := range [][2]string{
			{"msd", "msd"},
			{"acm", "serial"},
			{"drives", "drives"},
		} {
			value, exists := otg[item[0]]
			if !exists {
				continue
			}
			devices := ensureDict(otg, "devices")
			devices[item[1]] = value
			delete(otg, item[0])
		}
	}

	// Legacy kvmd.wol -> kvmd.gpio.drivers.__wol__ + scheme.__wol__
	if kvmd := walkDict(raw, "kvmd"); kvmd != nil {
		if wol := dictAt(kvmd, "wol"); wol != nil {
			gpio := ensureDict(kvmd, "gpio")
			drivers := ensureDict(gpio, "drivers")
			scheme := ensureDict(gpio, "scheme")

			driver := map[string]any{"type": "wol"}
			for key, value := range wol {
				driver[key] = value
			}
			drivers["__wol__"] = driver
			scheme["__wol__"] = map[string]any{
				"driver": "__wol__",
				"pin":    0,
				"mode":   "output",
				"switch": false,
			}
			delete(kvmd, "wol")
		}

		// Legacy kvmd.streamer flat options -> nested schemas.
		if streamer := dictAt(kvmd, "streamer"); streamer != nil {
			if value, exists := streamer["desired_fps"]; exists && value != nil {
				if _, ok := value.(map[string]any); !ok {
					streamer["desired_fps"] = map[string]any{"default": value}
				}
			}
			if value, exists := streamer["max_fps"]; exists && value != nil {
				ensureDict(streamer, "desired_fps")["max"] = value
				delete(streamer, "max_fps")
			}
			if value, exists := streamer["resolution"]; exists && value != nil {
				if _, ok := value.(map[string]any); !ok {
					streamer["resolution"] = map[string]any{"default": value}
				}
			}
			if value, exists := streamer["available_resolutions"]; exists && value != nil {
				ensureDict(streamer, "resolution")["available"] = value
				delete(streamer, "available_resolutions")
			}
		}
	}
}

// walkDict returns the nested dictionary at path, or nil when the path is
// missing or any intermediate value is not a dictionary.
func walkDict(root map[string]any, path ...string) map[string]any {
	current := root
	for _, key := range path {
		next, ok := current[key].(map[string]any)
		if !ok {
			return nil
		}
		current = next
	}
	return current
}

// dictAt returns the dictionary value for key, or nil.
func dictAt(root map[string]any, key string) map[string]any {
	value, _ := root[key].(map[string]any)
	return value
}

// ensureDict returns the dictionary value for key, creating it when needed.
func ensureDict(root map[string]any, key string) map[string]any {
	if value, ok := root[key].(map[string]any); ok {
		return value
	}
	value := map[string]any{}
	root[key] = value
	return value
}

func isFalse(value any) bool {
	switch typed := value.(type) {
	case bool:
		return !typed
	case int:
		return typed == 0
	case int64:
		return typed == 0
	case float64:
		return typed == 0
	}
	return false
}

func truthy(value any) bool {
	switch typed := value.(type) {
	case nil:
		return false
	case bool:
		return typed
	case string:
		return typed != ""
	case int:
		return typed != 0
	case int64:
		return typed != 0
	case float64:
		return typed != 0
	case []any:
		return len(typed) > 0
	case []string:
		return len(typed) > 0
	case map[string]any:
		return len(typed) > 0
	}
	return true
}
