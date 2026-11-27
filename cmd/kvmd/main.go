// Command kvmd is the main PiKVM daemon and the dispatcher for companion
// commands (kvmd-htpasswd, kvmd-totp, kvmd-override, ...).
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pikvm/pikvmgo/internal/apps/edidconf"
	"github.com/pikvm/pikvmgo/internal/apps/htpasswd"
	"github.com/pikvm/pikvmgo/internal/apps/media"
	"github.com/pikvm/pikvmgo/internal/apps/ngxmkconf"
	"github.com/pikvm/pikvmgo/internal/apps/override"
	"github.com/pikvm/pikvmgo/internal/apps/swapfiles"
	"github.com/pikvm/pikvmgo/internal/apps/totp"
	"github.com/pikvm/pikvmgo/internal/apps/vnc"
	"github.com/pikvm/pikvmgo/internal/logging"
)

var commands = map[string]func([]string) int{
	"htpasswd":         htpasswd.Run,
	"totp":             totp.Run,
	"override":         override.Run,
	"media":            media.Run,
	"vnc":              vnc.Run,
	"helper-swapfiles": swapfiles.Run,
	"edidconf":         edidconf.Run,
	"nginx-mkconf":     ngxmkconf.Run,
}

func main() {
	os.Exit(run(os.Args[0], os.Args[1:]))
}

func run(prog string, args []string) int {
	command, rest := dispatch(prog, args)
	if command == "" {
		return runDaemon(args)
	}
	handler, ok := commands[command]
	if !ok {
		fmt.Fprintf(os.Stderr, "%s: command %q is not implemented in this build\n", filepath.Base(prog), command)
		return 1
	}
	logging.Init(0)
	return handler(rest)
}

// dispatch supports both `kvmd <command> ...` and separate entry points such
// as `kvmd-htpasswd ...` (usually installed as symlinks to kvmd).
func dispatch(prog string, args []string) (string, []string) {
	base := filepath.Base(prog)
	if strings.HasPrefix(base, "kvmd-") {
		return strings.TrimPrefix(base, "kvmd-"), args
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return args[0], args[1:]
	}
	return "", args
}
