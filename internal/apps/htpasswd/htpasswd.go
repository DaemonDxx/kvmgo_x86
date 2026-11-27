// Package htpasswd implements the kvmd-htpasswd companion command.
package htpasswd

import (
	"bufio"
	"crypto/rand"
	"flag"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/term"

	"github.com/pikvm/pikvmgo/internal/apps/common"
	"github.com/pikvm/pikvmgo/internal/config"
	authhtpasswd "github.com/pikvm/pikvmgo/internal/plugins/auth/htpasswd"
	"github.com/pikvm/pikvmgo/internal/tools"
	"github.com/pikvm/pikvmgo/internal/validators"
)

// Run executes kvmd-htpasswd and returns a process exit code.
func Run(args []string) int {
	return run(args, os.Stdin, os.Stdout, os.Stderr)
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	cf := common.NewConfigFlags()
	fs := flag.NewFlagSet("kvmd-htpasswd", flag.ContinueOnError)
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
	if command != "list" && command != "add" && command != "set" && command != "del" {
		fmt.Fprintf(stderr, "kvmd-htpasswd: unknown command %q\n", command)
		printHelp(stderr)
		return 1
	}

	cmdFS := flag.NewFlagSet("kvmd-htpasswd "+command, flag.ContinueOnError)
	cmdFS.SetOutput(stderr)
	common.AddConfigFlags(cmdFS, cf)
	readStdin, quiet := false, false
	if command == "add" || command == "set" {
		cmdFS.BoolVar(&readStdin, "i", false, "Read password from stdin")
		cmdFS.BoolVar(&readStdin, "read-stdin", false, "Read password from stdin")
		cmdFS.BoolVar(&quiet, "q", false, "Don't show invalidation note")
		cmdFS.BoolVar(&quiet, "quiet", false, "Don't show invalidation note")
	} else if command == "del" {
		cmdFS.BoolVar(&quiet, "q", false, "Don't show invalidation note")
		cmdFS.BoolVar(&quiet, "quiet", false, "Don't show invalidation note")
	}
	positional, err := common.ParseFlagsAndArgs(cmdFS, rest[1:])
	if err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if command != "list" && len(positional) != 1 {
		fmt.Fprintln(stderr, "kvmd-htpasswd: exactly one user is required")
		return 1
	}
	if command == "list" && len(positional) != 0 {
		fmt.Fprintln(stderr, "kvmd-htpasswd: list does not accept arguments")
		return 1
	}

	if cf.DumpConfig || cf.DumpChanges {
		cfg, err := cf.Load(config.LoadFlags{Auth: true})
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-htpasswd:", err)
			return 1
		}
		out, err := config.Dump(cfg, cf.DumpChanges)
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-htpasswd:", err)
			return 1
		}
		fmt.Fprint(stdout, out)
		return 0
	}

	cfg, err := cf.Load(config.LoadFlags{Auth: true})
	if err != nil {
		fmt.Fprintln(stderr, "kvmd-htpasswd:", err)
		return 1
	}
	path, err := htpasswdPath(cfg)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	switch command {
	case "list":
		users, err := listUsers(path)
		if err != nil {
			fmt.Fprintln(stderr, "kvmd-htpasswd:", err)
			return 1
		}
		for _, user := range users {
			fmt.Fprintln(stdout, user)
		}
		return 0
	case "add":
		return changeUser(path, positional[0], true, readStdin, quiet, stdin, stdout, stderr)
	case "set":
		return changeUser(path, positional[0], false, readStdin, quiet, stdin, stdout, stderr)
	case "del":
		return deleteUser(path, positional[0], quiet, stderr)
	}
	return 1
}

func printHelp(w io.Writer) {
	fmt.Fprintln(w, "Usage: kvmd-htpasswd [options] <list|add|set|del> [user]")
	fmt.Fprintln(w, "Manage KVMD users (htpasswd auth only)")
}

func htpasswdPath(cfg *config.Section) (string, error) {
	kvmdCfg := cfg.Section("kvmd")
	if kvmdCfg == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd")
	}
	authCfg := kvmdCfg.Section("auth")
	if authCfg == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd.auth")
	}
	internal := authCfg.Section("internal")
	if internal == nil {
		return "", fmt.Errorf("missing %q section in configuration", "kvmd.auth.internal")
	}
	kind := internal.String("type")
	if kind != "htpasswd" {
		return "", fmt.Errorf("Error: KVMD internal auth does not use 'htpasswd' (now configured %q)", kind)
	}
	return internal.String("file"), nil
}

type htpasswdFile struct {
	lines []string
}

func loadFile(path string) (*htpasswdFile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &htpasswdFile{}, nil
		}
		return nil, err
	}
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(text, "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return &htpasswdFile{lines: lines}, nil
}

func listUsers(path string) ([]string, error) {
	file, err := loadFile(path)
	if err != nil {
		return nil, err
	}
	set := map[string]struct{}{}
	for _, line := range file.lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		user, _, ok := strings.Cut(line, ":")
		if ok {
			set[user] = struct{}{}
		}
	}
	users := make([]string, 0, len(set))
	for user := range set {
		users = append(users, user)
	}
	sort.Strings(users)
	return users, nil
}

func (f *htpasswdFile) hasUser(user string) bool {
	for _, line := range f.lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		name, _, ok := strings.Cut(line, ":")
		if ok && name == user {
			return true
		}
	}
	return false
}

func (f *htpasswdFile) setPassword(user, passwd string) error {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	hash := authhtpasswd.FormatSSHA512(passwd, salt)
	line := user + ":" + hash
	for i, existing := range f.lines {
		name, _, ok := strings.Cut(strings.TrimSpace(existing), ":")
		if ok && name == user {
			f.lines[i] = line
			return nil
		}
	}
	f.lines = append(f.lines, line)
	return nil
}

func (f *htpasswdFile) delete(user string) {
	out := f.lines[:0]
	for _, line := range f.lines {
		name, _, ok := strings.Cut(strings.TrimSpace(line), ":")
		if ok && name == user {
			continue
		}
		out = append(out, line)
	}
	f.lines = out
}

func (f *htpasswdFile) save(path string) error {
	content := strings.Join(f.lines, "\n")
	if content != "" {
		content += "\n"
	}
	return os.WriteFile(path, []byte(content), 0o600)
}

func changeUser(path, user string, create, readStdin, quiet bool, stdin io.Reader, stdout, stderr io.Writer) int {
	if err := validateUser(user); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	hasUser := false
	if err := tools.EditFileAtomic(path, func(tmp string) error {
		file, err := loadFile(tmp)
		if err != nil {
			return err
		}
		hasUser = file.hasUser(user)
		if create && hasUser {
			return fmt.Errorf("The user %q is already exists", user)
		}
		if !create && !hasUser {
			return fmt.Errorf("The user %q is not exist", user)
		}

		passwd, err := readPassword(user, readStdin, stdin, stderr)
		if err != nil {
			return err
		}
		if err := file.setPassword(user, passwd); err != nil {
			return err
		}
		return file.save(tmp)
	}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	if hasUser && !quiet {
		printInvalidateTip(stderr)
	}
	return 0
}

func deleteUser(path, user string, quiet bool, stderr io.Writer) int {
	if err := validateUser(user); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	hasUser := false
	if err := tools.EditFileAtomic(path, func(tmp string) error {
		file, err := loadFile(tmp)
		if err != nil {
			return err
		}
		hasUser = file.hasUser(user)
		if !hasUser {
			return fmt.Errorf("The user %q is not exist", user)
		}
		file.delete(user)
		return file.save(tmp)
	}); err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if hasUser && !quiet {
		printInvalidateTip(stderr)
	}
	return 0
}

func validateUser(user string) error {
	parsed, err := validators.User(user)
	if err != nil {
		return err
	}
	if parsed.(string) != user {
		return fmt.Errorf("invalid username %q", user)
	}
	return nil
}

func readPassword(user string, readStdin bool, stdin io.Reader, stderr io.Writer) (string, error) {
	reader := bufio.NewReader(stdin)
	if readStdin {
		line, err := reader.ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		return validatePassword(strings.TrimRight(line, "\r\n"))
	}

	if file, ok := stdin.(*os.File); ok && term.IsTerminal(int(file.Fd())) {
		fmt.Fprint(stderr, "Password: ")
		first, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(stderr, "Repeat: ")
		second, err := term.ReadPassword(int(file.Fd()))
		fmt.Fprintln(stderr)
		if err != nil {
			return "", err
		}
		if string(first) != string(second) {
			return "", fmt.Errorf("Sorry, passwords do not match")
		}
		return validatePassword(string(first))
	}

	fmt.Fprint(stderr, "Password: ")
	first, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	fmt.Fprint(stderr, "Repeat: ")
	second, err := reader.ReadString('\n')
	if err != nil && err != io.EOF {
		return "", err
	}
	if strings.TrimRight(first, "\r\n") != strings.TrimRight(second, "\r\n") {
		return "", fmt.Errorf("Sorry, passwords do not match")
	}
	return validatePassword(strings.TrimRight(first, "\r\n"))
}

func validatePassword(passwd string) (string, error) {
	parsed, err := validators.Passwd(passwd)
	if err != nil {
		return "", err
	}
	return parsed.(string), nil
}

func printInvalidateTip(stderr io.Writer) {
	fmt.Fprint(stderr, `
# Note: Users logged in with this username will stay logged in.
# To invalidate their cookies you need to restart kvmd & kvmd-nginx:
#    systemctl restart kvmd kvmd-nginx
# Be careful, this will break your connection to the PiKVM
# and may affect the GPIO relays state. Also don't forget to edit
# the files /etc/kvmd/{vncpasswd,ipmipasswd} and restart
# the corresponding services kvmd-vnc & kvmd-ipmi if necessary.
`)
}
