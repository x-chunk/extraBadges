// Package admincli implements "orbit admin", a client of the admin API.
package admincli

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
)

// Exit codes, part of the contract.
const (
	exitOK          = 0
	exitServerError = 1
	exitUsage       = 2
	exitUnreachable = 3
)

const defaultURL = "http://127.0.0.1:8080"

// IO is what the command reads and writes.
type IO struct {
	In       io.Reader
	Out, Err io.Writer
	Getenv   func(string) string
}

// flags holds the flags of every command.
type flags struct {
	url         string
	json        bool
	emoji       int64
	description string
	minCode     int64
	maxCode     int64
	note        string
	recommended string
	minimum     string
	releaseURL  string
	yes         bool

	set map[string]bool // flags given on the command line
}

type command struct {
	name     string // e.g. "badges set"
	arg      string // the positional argument, if the command takes one
	flags    []string
	required []string
	synopsis string // flags as shown in the usage
	run      func(c *call) error
}

var commands = []command{
	{name: "badges list", run: badgesList},
	{name: "badges get", arg: "user_id", run: badgesGet},
	{name: "badges set", arg: "user_id", flags: []string{"emoji", "description"}, required: []string{"emoji"},
		synopsis: "--emoji <emoji_id> [--description <text>]", run: badgesSet},
	{name: "badges delete", arg: "user_id", run: badgesDelete},
	{name: "features list", run: featuresList},
	{name: "features disable", arg: "feature_id", flags: []string{"min-version-code", "max-version-code", "note"},
		synopsis: "[--min-version-code N] [--max-version-code N] [--note <text>]", run: featuresDisable},
	{name: "features enable", arg: "feature_id", run: featuresEnable},
	{name: "versions show", run: versionsShow},
	{name: "versions set", flags: []string{"recommended", "minimum", "release-url"}, required: []string{"release-url"},
		synopsis: "[--recommended <code>:<name>] [--minimum <code>:<name>] --release-url <url>", run: versionsSet},
	{name: "users show", arg: "user_id", run: usersShow},
	{name: "users delete", arg: "user_id", flags: []string{"yes"}, synopsis: "[--yes]", run: usersDelete},
	{name: "stats", run: stats},
}

// call is one run of a command.
type call struct {
	IO
	flags
	arg   string
	token string
}

type usageError string

func (e usageError) Error() string { return string(e) }

// Run executes "orbit admin <args>" and returns the exit code.
func Run(args []string, stdio IO) int {
	err := run(args, stdio)
	var (
		usage  usageError
		server *serverError
	)
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, flag.ErrHelp):
		printUsage(stdio.Out)
		return exitOK
	case errors.As(err, &usage):
		fmt.Fprintf(stdio.Err, "orbit admin: %s\nRun \"orbit admin --help\" for usage.\n", usage)
		return exitUsage
	case errors.As(err, &server), errors.Is(err, errAborted):
		fmt.Fprintf(stdio.Err, "orbit admin: %s\n", err)
		return exitServerError
	default:
		fmt.Fprintf(stdio.Err, "orbit admin: cannot reach Orbit: %s\n", err)
		return exitUnreachable
	}
}

func run(args []string, stdio IO) error {
	c := &call{IO: stdio}
	words, err := c.parse(args)
	if err != nil {
		return err
	}
	cmd, rest, err := find(words)
	if err != nil {
		return err
	}
	want := 0
	if cmd.arg != "" {
		want = 1
	}
	if len(rest) != want {
		if want == 0 {
			return usageError(fmt.Sprintf("%s takes no arguments", cmd.name))
		}
		return usageError(fmt.Sprintf("%s takes one argument, <%s>", cmd.name, cmd.arg))
	}
	if want == 1 {
		c.arg = rest[0]
	}
	if cmd.arg == "user_id" {
		if id, err := strconv.ParseInt(c.arg, 10, 64); err != nil || id <= 0 {
			return usageError("<user_id> must be a positive integer")
		}
	}
	for name := range c.set {
		if name != "url" && name != "json" && !slices.Contains(cmd.flags, name) {
			return usageError(fmt.Sprintf("%s has no flag --%s", cmd.name, name))
		}
	}
	for _, name := range cmd.required {
		if !c.set[name] {
			return usageError(fmt.Sprintf("%s needs --%s", cmd.name, name))
		}
	}
	if c.token = c.Getenv("ORBIT_ADMIN_TOKEN"); c.token == "" {
		return usageError("ORBIT_ADMIN_TOKEN is not set")
	}
	return cmd.run(c)
}

// parse reads flags from anywhere in args and returns the other words.
func (c *call) parse(args []string) ([]string, error) {
	fs := flag.NewFlagSet("orbit admin", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	url := c.Getenv("ORBIT_ADMIN_URL")
	if url == "" {
		url = defaultURL
	}
	fs.StringVar(&c.url, "url", url, "")
	fs.BoolVar(&c.json, "json", false, "")
	fs.Int64Var(&c.emoji, "emoji", 0, "")
	fs.StringVar(&c.description, "description", "", "")
	fs.Int64Var(&c.minCode, "min-version-code", 0, "")
	fs.Int64Var(&c.maxCode, "max-version-code", 0, "")
	fs.StringVar(&c.note, "note", "", "")
	fs.StringVar(&c.recommended, "recommended", "", "")
	fs.StringVar(&c.minimum, "minimum", "", "")
	fs.StringVar(&c.releaseURL, "release-url", "", "")
	fs.BoolVar(&c.yes, "yes", false, "")

	// The flag package stops at the first word, so resume after each one.
	var words []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError(err.Error())
		}
		if fs.NArg() == 0 {
			break
		}
		words = append(words, fs.Arg(0))
		args = fs.Args()[1:]
	}
	c.set = make(map[string]bool)
	fs.Visit(func(f *flag.Flag) { c.set[f.Name] = true })
	return words, nil
}

func find(words []string) (command, []string, error) {
	for _, cmd := range commands {
		name := strings.Fields(cmd.name)
		if len(words) >= len(name) && slices.Equal(words[:len(name)], name) {
			return cmd, words[len(name):], nil
		}
	}
	if len(words) == 0 {
		return command{}, nil, usageError("no command given")
	}
	return command{}, nil, usageError(fmt.Sprintf("unknown command %q", strings.Join(words, " ")))
}

func printUsage(w io.Writer) {
	fmt.Fprint(w, "usage: orbit admin [--url <url>] [--json] <command>\n\ncommands:\n")
	for _, cmd := range commands {
		line := "  " + cmd.name
		if cmd.arg != "" {
			line += " <" + cmd.arg + ">"
		}
		if cmd.synopsis != "" {
			line += " " + cmd.synopsis
		}
		fmt.Fprintln(w, line)
	}
	fmt.Fprintf(w, `
environment:
  ORBIT_ADMIN_TOKEN  admin token, required
  ORBIT_ADMIN_URL    server URL, default %s
`, defaultURL)
}
