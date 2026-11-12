// Package totp implements the kvmd-totp companion command.
package totp

import (
	"crypto/rand"
	"encoding/base32"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/boombuler/barcode/qr"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/config"
)

// Run executes kvmd-totp and returns a process exit code.
func Run(args []string) int {
	return run(args, os.Stdout, os.Stderr)
}

func run(args []string, stdout, stderr io.Writer) int {
	cf := common.NewConfigFlags()
	fs := flag.NewFlagSet("kvmd-totp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	common.AddConfigFlags(fs, cf)
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}

	rest := fs.Args()
	if len(rest) == 0 {
		printHelp(stdout)
		return 0
	}
	command := rest[0]
	if command != "init" && command != "show" && command != "del" {
		fmt.Fprintf(stderr, "kvmd-totp: unknown command %q\n", command)
		printHelp(stderr)
		return 1
	}

	cmdFS := flag.NewFlagSet("kvmd-totp "+command, flag.ContinueOnError)
	cmdFS.SetOutput(stderr)
	common.AddConfigFlags(cmdFS, cf)
	force, name := false, ""
	if command == "init" {
		cmdFS.BoolVar(&force, "f", false, "Overwrite an existing secret")
		cmdFS.BoolVar(&force, "force", false, "Overwrite an existing secret")
		cmdFS.StringVar(&name, "n", "", "The PiKVM instance name, FQDN by default")
		cmdFS.StringVar(&name, "name", "", "The PiKVM instance name, FQDN by default")
	} else if command == "show" {
		cmdFS.StringVar(&name, "n", "", "The PiKVM instance name, FQDN by default")
		cmdFS.StringVar(&name, "name", "", "The PiKVM instance name, FQDN by default")
	}
	positional, err := common.ParseFlagsAndArgs(cmdFS, rest[1:])
	if err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if len(positional) != 0 {
		fmt.Fprintln(stderr, "kvmd-totp: unexpected arguments")
		return 1
	}

	if cf.DumpConfig || cf.DumpChanges {
		cfg, err := cf.Load()
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-totp:", err)
			return 1
		}
		out, err := config.Dump(cfg, cf.DumpChanges)
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-totp:", err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0
	}

	cfg, err := cf.Load()
	if err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	path, err := secretPath(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	switch command {
	case "init":
		return initSecret(path, force, name, stdout, stderr)
	case "show":
		return showSecret(path, name, stdout, stderr)
	case "del":
		return deleteSecret(path, stdout, stderr)
	}
	return 1
}

func printHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: kvmd-totp [options] <init|show|del>")
	fmt.Fprintln(w, "Manage KVMD TOTP secret")
}

func secretPath(cfg *config.Section) (string, error) {
	kvmdCfg := cfg.Section("kvmd")
	if kvmdCfg == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd")
	}
	authCfg := kvmdCfg.Section("auth")
	if authCfg == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd.auth")
	}
	totpCfg := authCfg.Section("totp")
	if totpCfg == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd.auth.totp")
	}
	secret := totpCfg.Section("secret")
	if secret == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd.auth.totp.secret")
	}
	path := secret.String("file")
	if path == "" {
		return "", fmt.Errorf("Error: TOTP file path is empty (i.e. it was disabled)")
	}
	return path, nil
}

func readSecret(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", nil
		}
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func randomSecret() (string, error) {
	buf := make([]byte, 20)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(buf), nil
}

func initSecret(path string, force bool, name string, stdout, stderr io.Writer) int {
	if !force {
		secret, err := readSecret(path)
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-totp:", err)
			return 1
		}
		if secret != "" {
			fmt.Fprintln(stderr, "Error: the TOTP secret already exists")
			return 1
		}
	}
	secret, err := randomSecret()
	if err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	return printSecret(secret, name, stdout, stderr)
}

func showSecret(path string, name string, stdout, stderr io.Writer) int {
	secret, err := readSecret(path)
	if err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	if secret == "" {
		fmt.Fprintln(stderr, "Error: TOTP secret is not configured")
		return 1
	}
	return printSecret(secret, name, stdout, stderr)
}

func deleteSecret(path string, stdout, stderr io.Writer) int {
	if err := os.WriteFile(path, []byte(""), 0o600); err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	fmt.Fprintln(stdout, "TOTP is disabled now")
	return 0
}

func printSecret(secret, name string, stdout, stderr io.Writer) int {
	if name == "" {
		name, _ = os.Hostname()
	}
	uri := provisioningURI(secret, name)
	fmt.Fprintf(stdout, "\nSecret: %s\n\n", secret)
	fmt.Fprintf(stdout, "URI: %s\n\n", uri)
	if err := printQR(stdout, uri); err != nil {
		fmt.Fprintln(stderr, "kvmd-totp:", err)
		return 1
	}
	fmt.Fprintln(stdout)
	return 0
}

func provisioningURI(secret, name string) string {
	label := url.PathEscape("PiKVM:" + name)
	return "otpauth://totp/" + label + "?secret=" + url.QueryEscape(secret) + "&issuer=PiKVM"
}

func printQR(w io.Writer, text string) error {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return err
	}
	bounds := code.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	const quiet = 4
	dark := func(x, y int) bool {
		if x < 0 || y < 0 || x >= width || y >= height {
			return false
		}
		r, g, b, a := code.At(bounds.Min.X+x, bounds.Min.Y+y).RGBA()
		return a != 0 && (r+g+b)/3 < 0x8000
	}

	for y := -quiet; y < height+quiet; y += 2 {
		for x := -quiet; x < width+quiet; x++ {
			top := dark(x, y)
			bottom := dark(x, y+1)
			switch {
			case top && bottom:
				fmt.Fprint(w, "█")
			case top:
				fmt.Fprint(w, "▀")
			case bottom:
				fmt.Fprint(w, "▄")
			default:
				fmt.Fprint(w, " ")
			}
		}
		fmt.Fprintln(w)
	}
	return nil
}
