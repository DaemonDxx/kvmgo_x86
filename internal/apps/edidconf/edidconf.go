// Package edidconf implements the KVMD EDID editor command.
package edidconf

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/edid"
	"github.com/pikvm/pikvmgo/internal/validators"
)

func Run(args []string) int { return run(args, os.Stdin, os.Stdout, os.Stderr) }

type editorIO struct {
	findDisplay func() (string, error)
	control     func(io.Writer, ...string) error
	pause       func(time.Duration)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runEditor(args, stdin, stdout, stderr, editorIO{displayPath, controlDevice, time.Sleep})
}

func controlDevice(stderr io.Writer, args ...string) error {
	cmd := exec.Command("/usr/bin/v4l2-ctl", args...)
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	return cmd.Run()
}

func runEditor(args []string, stdin io.Reader, stdout, stderr io.Writer, deps editorIO) int {
	fs := flag.NewFlagSet("kvmd-edidconf", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var path, exportHex, exportBin, imp, preset, device, presets, audio, mfc, product, serial, name, monitorSerial string
	var display, ids, clearEDID, apply bool
	fs.StringVar(&path, "f", "/etc/kvmd/tc358743-edid.hex", "EDID path")
	fs.StringVar(&path, "edid", "/etc/kvmd/tc358743-edid.hex", "EDID path")
	fs.StringVar(&exportHex, "export-hex", "", "Export hex")
	fs.StringVar(&exportBin, "export-bin", "", "Export binary")
	fs.StringVar(&imp, "import", "", "Import hex/binary")
	fs.StringVar(&preset, "import-preset", "", "Import preset")
	fs.StringVar(&presets, "presets", "/usr/share/kvmd/configs.default/kvmd/edid", "Presets directory")
	fs.StringVar(&device, "device", "/dev/kvmd-video", "Video device")
	fs.StringVar(&audio, "set-audio", "", "Enable audio")
	fs.StringVar(&mfc, "set-mfc-id", "", "Manufacturer")
	fs.StringVar(&product, "set-product-id", "", "Product ID")
	fs.StringVar(&serial, "set-serial", "", "Serial number")
	fs.StringVar(&name, "set-monitor-name", "", "Monitor name")
	fs.StringVar(&monitorSerial, "set-monitor-serial", "", "Monitor serial")
	fs.BoolVar(&display, "import-display", false, "Import OUT2 EDID")
	fs.BoolVar(&ids, "import-display-ids", false, "Import OUT2 IDs")
	fs.BoolVar(&clearEDID, "clear", false, "Clear device EDID")
	fs.BoolVar(&apply, "apply", false, "Apply device EDID")
	rest, err := common.ParseFlagsAndArgs(fs, args)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "kvmd-edidconf:", err); return 1 }
	if len(rest) > 0 {
		return fail(fmt.Errorf("unexpected arguments"))
	}
	provided := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { provided[f.Name] = true })
	load := func(path string) (*edid.Edid, error) {
		var data []byte
		var err error
		if path == "-" {
			data, err = io.ReadAll(stdin)
		} else {
			data, err = os.ReadFile(path)
		}
		if err != nil {
			return nil, err
		}
		return edid.Parse(data)
	}
	var base *edid.Edid
	if preset != "" {
		variant := ""
		p := strings.SplitN(preset, ".", 2)
		pname := p[0]
		switch pname {
		case "v0", "v1", "v2", "v3", "v4mini", "v4plus":
		default:
			return fail(fmt.Errorf("unknown preset %q", preset))
		}
		if len(p) == 2 {
			variant = p[1]
			valid := (variant == "1080p-by-default" && (pname == "v0" || pname == "v1" || pname == "v2" || pname == "v3")) || (variant == "no-1920x1200" && (pname == "v4mini" || pname == "v4plus"))
			if !valid {
				return fail(fmt.Errorf("unknown preset %q", preset))
			}
			base, err = load(filepath.Join(presets, pname+".hex"))
			if err != nil {
				return fail(err)
			}
			pname = "_" + variant
		}
		imp = filepath.Join(presets, pname+".hex")
	}
	if display {
		imp, err = deps.findDisplay()
		if err != nil {
			return fail(err)
		}
	}
	orig := path
	if imp != "" {
		exportHex = path
		path = imp
	}
	e, err := load(path)
	if err != nil {
		return fail(err)
	}
	changed := false
	if ids {
		p, err := deps.findDisplay()
		if err != nil {
			return fail(err)
		}
		src, err := load(p)
		if err != nil {
			return fail(err)
		}
		if err = adoptIDs(e, src); err != nil {
			return fail(err)
		}
		changed = true
	}
	// Match Python's alphabetical order of setters, including preset defaults.
	setters := []struct {
		flag string
		get  func(*edid.Edid) (string, error)
		set  func(string) error
	}{
		{"set-audio", func(e *edid.Edid) (string, error) { v, err := e.Audio(); return strconv.FormatBool(v), err }, func(v string) error {
			b, err := validators.Bool(v)
			if err != nil {
				return err
			}
			return e.SetAudio(b.(bool))
		}},
		{"set-mfc-id", func(e *edid.Edid) (string, error) { return e.Manufacturer(), nil }, e.SetManufacturer},
		{"set-monitor-name", func(e *edid.Edid) (string, error) { return e.Text(0xfc) }, func(v string) error { return e.SetText(0xfc, v) }},
		{"set-monitor-serial", func(e *edid.Edid) (string, error) { return e.Text(0xff) }, func(v string) error { return e.SetText(0xff, v) }},
		{"set-product-id", func(e *edid.Edid) (string, error) { return strconv.Itoa(int(e.Product())), nil }, func(v string) error {
			n, err := strconv.ParseUint(v, 10, 16)
			if err == nil {
				e.SetProduct(uint16(n))
			}
			return err
		}},
		{"set-serial", func(e *edid.Edid) (string, error) { return strconv.FormatUint(uint64(e.Serial()), 10), nil }, func(v string) error {
			n, err := strconv.ParseUint(v, 10, 32)
			if err == nil {
				e.SetSerial(uint32(n))
			}
			return err
		}},
	}
	values := map[string]string{"set-audio": audio, "set-mfc-id": mfc, "set-monitor-name": name, "set-monitor-serial": monitorSerial, "set-product-id": product, "set-serial": serial}
	for _, s := range setters {
		value := values[s.flag]
		if !provided[s.flag] {
			if base == nil {
				continue
			}
			value, err = s.get(base)
			if errors.Is(err, edid.ErrNoBlock) {
				continue
			}
			if err != nil {
				return fail(err)
			}
		}
		if err = s.set(value); err != nil {
			return fail(err)
		}
		changed = true
	}
	write := func(path string, data []byte) error {
		if path == "-" {
			_, err := stdout.Write(data)
			return err
		}
		return os.WriteFile(path, data, 0644)
	}
	switch {
	case exportHex != "":
		err = write(exportHex, e.Hex())
	case exportBin != "":
		err = write(exportBin, e.Binary())
	case changed:
		err = write(path, e.Hex())
	}
	if err != nil {
		return fail(err)
	}
	fmt.Fprintf(stderr, "Manufacturer ID: %s\nProduct ID:      0x%04X (%d)\nSerial number:   0x%08X (%d)\n", e.Manufacturer(), e.Product(), e.Product(), e.Serial(), e.Serial())
	for _, item := range []struct {
		label string
		tag   byte
	}{{"Monitor name:   ", 0xfc}, {"Monitor serial: ", 0xff}} {
		if value, err := e.Text(item.tag); err == nil {
			fmt.Fprintln(stderr, item.label, value)
		}
	}
	if value, err := e.Audio(); err == nil {
		word := "no"
		if value {
			word = "yes"
		}
		fmt.Fprintln(stderr, "Audio:          ", word)
	}
	ctl := func(args ...string) error { return deps.control(stderr, args...) }
	if clearEDID {
		if err = ctl("--device="+device, "--clear-edid"); err != nil {
			return fail(err)
		}
		if apply {
			deps.pause(time.Second)
		}
	}
	if apply {
		if err = ctl("--device="+device, "--set-edid=file="+orig, "--info-edid"); err != nil {
			return fail(err)
		}
	}
	return 0
}

func displayPath() (string, error) {
	return displayPathAt("/dev/dri/by-path/platform-gpu-card", "/sys/devices/platform/gpu/drm")
}

func displayPathAt(linkPath, drmPath string) (string, error) {
	link, err := os.Readlink(linkPath)
	if err != nil {
		return "", err
	}
	card := filepath.Base(link)
	dir := filepath.Join(drmPath, card, card+"-HDMI-A-2")
	status, err := os.ReadFile(filepath.Join(dir, "status"))
	if err != nil {
		return "", err
	}
	if strings.HasPrefix(string(status), "d") {
		return "", fmt.Errorf("No display found")
	}
	return filepath.Join(dir, "edid"), nil
}
func adoptIDs(dest, src *edid.Edid) error {
	name, err := src.Text(0xfc)
	if err != nil {
		return err
	}
	if err = dest.SetText(0xfc, name); err != nil {
		return err
	}
	if _, err := dest.Text(0xff); err == nil {
		serial, err := src.Text(0xff)
		if errors.Is(err, edid.ErrNoBlock) {
			serial = fmt.Sprintf("%08X", src.Serial())
		} else if err != nil {
			return err
		}
		if err = dest.SetText(0xff, serial); err != nil {
			return err
		}
	}
	if err = dest.SetManufacturer(src.Manufacturer()); err != nil {
		return err
	}
	dest.SetProduct(src.Product())
	dest.SetSerial(src.Serial())
	return nil
}
