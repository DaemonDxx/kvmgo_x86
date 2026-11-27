// Package ngxmkconf implements the kvmd-nginx-mkconf companion command.
package ngxmkconf

import (
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strconv"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/config"
)

//go:embed render.py
var renderer string

func Run(args []string) int {
	return run(args, os.Stdin, os.Stdout, os.Stderr)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	const name = "kvmd-nginx-mkconf"
	cf := common.NewConfigFlags()
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "Usage: kvmd-nginx-mkconf [options] INPUT OUTPUT")
		fs.PrintDefaults()
	}
	common.AddConfigFlags(fs, cf)
	var printResult bool
	fs.BoolVar(&printResult, "p", false, "Also print the generated config to stdout")
	fs.BoolVar(&printResult, "print", false, "Also print the generated config to stdout")
	flagArgs, literalPaths := args, []string(nil)
	if i := slices.Index(args, "--"); i >= 0 {
		flagArgs, literalPaths = args[:i], args[i+1:]
	}
	paths, err := common.ParseFlagsAndArgs(fs, flagArgs)
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		return 2
	}
	paths = append(paths, literalPaths...)
	dump := cf.DumpConfig || cf.DumpChanges
	if !dump && len(paths) != 2 {
		fs.Usage()
		return 2
	}
	fail := func(err error) int {
		fmt.Fprintln(stderr, name+":", err)
		return 1
	}
	cfg, err := cf.Load()
	if err != nil {
		return fail(err)
	}
	if dump {
		data, err := config.Dump(cfg, cf.DumpChanges)
		if err != nil {
			return fail(err)
		}
		if _, err := fmt.Fprint(stdout, data); err != nil {
			return fail(err)
		}
		return 0
	}

	nginx := cfg.Section("nginx")
	http, https := nginx.Section("http"), nginx.Section("https")
	values, err := json.Marshal(map[string]any{
		"http_ipv4":     http.String("ipv4"),
		"http_ipv6":     http.String("ipv6"),
		"http_port":     http.Int("port"),
		"https_enabled": https.Bool("enabled"),
		"https_ipv4":    https.String("ipv4"),
		"https_ipv6":    https.String("ipv6"),
		"https_port":    https.Int("port"),
	})
	if err != nil {
		return fail(err)
	}
	// Pass data as arguments so template code can still read the caller's stdin.
	pythonArgs := []string{"-c", renderer, string(values), paths[0], paths[1], strconv.FormatBool(printResult), os.Args[0]}
	cmd := exec.Command("python3", append(pythonArgs, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() > 0 {
			return exit.ExitCode()
		}
		return fail(fmt.Errorf("run Python 3/Mako renderer: %w", err))
	}
	return 0
}
