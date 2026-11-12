package config

import (
	"reflect"
	"testing"
)

func TestPatchRawGPIOPulse(t *testing.T) {
	raw := map[string]any{
		"kvmd": map[string]any{
			"gpio": map[string]any{
				"scheme": map[string]any{
					"false": map[string]any{"pulse": false, "keep": 1},
					"zero":  map[string]any{"pulse": 0},
					"true":  map[string]any{"pulse": true},
					"other": map[string]any{"pulse": map[string]any{"delay": 1}},
				},
			},
		},
	}
	PatchRaw(raw)

	scheme := walkDict(raw, "kvmd", "gpio", "scheme")
	for _, key := range []string{"false", "zero"} {
		params := scheme[key].(map[string]any)
		want := map[string]any{"delay": 0}
		if !reflect.DeepEqual(params["pulse"], want) {
			t.Fatalf("%s.pulse = %#v, want %#v", key, params["pulse"], want)
		}
	}
	if got := scheme["false"].(map[string]any)["keep"]; got != 1 {
		t.Fatalf("neighbour key was lost: %v", got)
	}
	if got := scheme["true"].(map[string]any)["pulse"]; got != true {
		t.Fatalf("true pulse was changed: %v", got)
	}
	if got := scheme["other"].(map[string]any)["pulse"]; !reflect.DeepEqual(got, map[string]any{"delay": 1}) {
		t.Fatalf("dict pulse was changed: %#v", got)
	}
}

func TestPatchRawOTGNet(t *testing.T) {
	raw := map[string]any{
		"otgnet": map[string]any{
			"iface":    map[string]any{"ip_cmd": []any{"ip"}, "keep": 1},
			"firewall": map[string]any{"iptables_cmd": []any{"iptables"}},
			"commands": map[string]any{"existing": "yes"},
		},
	}
	PatchRaw(raw)

	otgnet := walkDict(raw, "otgnet")
	commands := otgnet["commands"].(map[string]any)
	if !reflect.DeepEqual(commands["ip_cmd"], []any{"ip"}) {
		t.Fatalf("ip_cmd = %#v", commands["ip_cmd"])
	}
	if !reflect.DeepEqual(commands["iptables_cmd"], []any{"iptables"}) {
		t.Fatalf("iptables_cmd = %#v", commands["iptables_cmd"])
	}
	if commands["existing"] != "yes" {
		t.Fatalf("existing commands were lost: %#v", commands)
	}
	if _, ok := otgnet["iface"].(map[string]any)["ip_cmd"]; ok {
		t.Fatal("iface.ip_cmd was not removed")
	}
}

func TestPatchRawOTG(t *testing.T) {
	raw := map[string]any{
		"otg": map[string]any{
			"msd":     map[string]any{"a": 1},
			"acm":     map[string]any{"b": 2},
			"drives":  map[string]any{"c": 3},
			"devices": map[string]any{"keep": true},
		},
	}
	PatchRaw(raw)

	otg := walkDict(raw, "otg")
	devices := otg["devices"].(map[string]any)
	if !reflect.DeepEqual(devices["msd"], map[string]any{"a": 1}) {
		t.Fatalf("devices.msd = %#v", devices["msd"])
	}
	if !reflect.DeepEqual(devices["serial"], map[string]any{"b": 2}) {
		t.Fatalf("devices.serial = %#v", devices["serial"])
	}
	if !reflect.DeepEqual(devices["drives"], map[string]any{"c": 3}) {
		t.Fatalf("devices.drives = %#v", devices["drives"])
	}
	if devices["keep"] != true {
		t.Fatalf("existing devices were lost: %#v", devices)
	}
	for _, key := range []string{"msd", "acm", "drives"} {
		if _, ok := otg[key]; ok {
			t.Fatalf("otg.%s was not removed", key)
		}
	}
}

func TestPatchRawWOL(t *testing.T) {
	raw := map[string]any{
		"kvmd": map[string]any{
			"wol": map[string]any{"mac": "aa:bb:cc:dd:ee:ff", "type": "custom"},
		},
	}
	PatchRaw(raw)

	kvmd := walkDict(raw, "kvmd")
	if _, ok := kvmd["wol"]; ok {
		t.Fatal("kvmd.wol was not removed")
	}
	driver := walkDict(raw, "kvmd", "gpio", "drivers", "__wol__")
	want := map[string]any{"type": "custom", "mac": "aa:bb:cc:dd:ee:ff"}
	if !reflect.DeepEqual(driver, want) {
		t.Fatalf("__wol__ driver = %#v, want %#v", driver, want)
	}
	channel := walkDict(raw, "kvmd", "gpio", "scheme", "__wol__")
	wantChannel := map[string]any{
		"driver": "__wol__",
		"pin":    0,
		"mode":   "output",
		"switch": false,
	}
	if !reflect.DeepEqual(channel, wantChannel) {
		t.Fatalf("__wol__ scheme = %#v, want %#v", channel, wantChannel)
	}
}

func TestPatchRawStreamer(t *testing.T) {
	raw := map[string]any{
		"kvmd": map[string]any{
			"streamer": map[string]any{
				"desired_fps":           30,
				"max_fps":               60,
				"resolution":            "1920x1080",
				"available_resolutions": []any{"1920x1080", "1280x720"},
				"quality":               80,
			},
		},
	}
	PatchRaw(raw)

	streamer := walkDict(raw, "kvmd", "streamer")
	wantFPS := map[string]any{"default": 30, "max": 60}
	if !reflect.DeepEqual(streamer["desired_fps"], wantFPS) {
		t.Fatalf("desired_fps = %#v, want %#v", streamer["desired_fps"], wantFPS)
	}
	wantResolution := map[string]any{
		"default":   "1920x1080",
		"available": []any{"1920x1080", "1280x720"},
	}
	if !reflect.DeepEqual(streamer["resolution"], wantResolution) {
		t.Fatalf("resolution = %#v, want %#v", streamer["resolution"], wantResolution)
	}
	if _, ok := streamer["max_fps"]; ok {
		t.Fatal("max_fps was not removed")
	}
	if _, ok := streamer["available_resolutions"]; ok {
		t.Fatal("available_resolutions was not removed")
	}
	if streamer["quality"] != 80 {
		t.Fatalf("quality was lost: %v", streamer["quality"])
	}
}

func TestPatchRawStreamerKeepsNestedDicts(t *testing.T) {
	raw := map[string]any{
		"kvmd": map[string]any{
			"streamer": map[string]any{
				"desired_fps": map[string]any{"default": 25},
				"max_fps":     50,
				"resolution":  map[string]any{"default": "640x480"},
			},
		},
	}
	PatchRaw(raw)

	streamer := walkDict(raw, "kvmd", "streamer")
	wantFPS := map[string]any{"default": 25, "max": 50}
	if !reflect.DeepEqual(streamer["desired_fps"], wantFPS) {
		t.Fatalf("desired_fps = %#v, want %#v", streamer["desired_fps"], wantFPS)
	}
	if !reflect.DeepEqual(streamer["resolution"], map[string]any{"default": "640x480"}) {
		t.Fatalf("resolution = %#v", streamer["resolution"])
	}
}

func TestPatchRawNil(t *testing.T) {
	PatchRaw(nil)
}
