// Command tonveil sets up and configures a Tonveil server through its API.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// version is set when the program is built.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdin, os.Stdout, os.Stderr))
}

// cli is one invocation.
type cli struct {
	ctx    context.Context
	getenv func(string) string
	stdin  io.Reader
	in     *bufio.Reader
	// out takes answers, info everything said to a person.
	out, info io.Writer
	lang      i18n.Lang

	// Options every command takes.
	url, fingerprint, configFile string
	json                         bool

	connected *client
	// ended says that stdin has nothing more.
	ended bool
}

func (c *cli) say(key i18n.Key, args ...any) { fmt.Fprintln(c.info, c.lang.T(key, args...)) }

func (c *cli) text(key i18n.Key, args ...any) string { return c.lang.T(key, args...) }

// failure is an error with a translated message.
type failure struct {
	key  i18n.Key
	args []any
}

func (f *failure) Error() string { return i18n.EN.T(f.key, f.args...) }

func fail(key i18n.Key, args ...any) error { return &failure{key, args} }

// usageError ends with exit code 2 and the usage of the command.
type usageError struct{ reason string }

func (u *usageError) Error() string { return u.reason }

// input is what a command got on its command line.
type input struct {
	args []string
	o    *options
	// set holds the names of the options that were given.
	set map[string]bool
}

// command is one entry of the command line. The documentation is checked
// against this table.
type command struct {
	group, verb string
	// args describes what follows the command.
	args string
	// min and max count the arguments; max -1 is any number.
	min, max int
	flags    []string
	run      func(c *cli, in input) error
}

func (cmd command) name() string { return strings.TrimSpace(cmd.group + " " + cmd.verb) }

func (cmd command) usage() string { return strings.TrimSpace(cmd.name() + " " + cmd.args) }

// groups lists the groups of commands in the order of the help.
var groups = []struct {
	name    string
	summary i18n.Key
}{
	{"setup", i18n.CtlGroupSetup},
	{"login", i18n.CtlGroupLogin},
	{"logout", i18n.CtlGroupLogin},
	{"status", i18n.CtlGroupStatus},
	{"settings", i18n.CtlGroupSettings},
	{"keys", i18n.CtlGroupKeys},
	{"streams", i18n.CtlGroupStreams},
	{"djs", i18n.CtlGroupDJs},
	{"locations", i18n.CtlGroupLocations},
	{"import-folders", i18n.CtlGroupImports},
	{"tls", i18n.CtlGroupTLS},
	{"geoip", i18n.CtlGroupGeoIP},
	{"backup", i18n.CtlGroupBackup},
	{"api", i18n.CtlGroupAPI},
	{"version", i18n.CtlGroupVersion},
}

func commands() []command {
	all := []command{
		{group: "setup", flags: []string{"key-file"}, run: runSetup},
		{group: "login", flags: []string{"key-file"}, run: runLogin},
		{group: "logout", run: runLogout},
		{group: "status", run: runStatus},
		{group: "version", run: runVersion},
		{group: "api", args: "METHOD PATH [--data JSON|@FILE|-] [--upload FILE]", min: 2, max: 2,
			flags: []string{"data", "upload"}, run: runAPI},
	}
	all = append(all, resourceCommands()...)
	return append(all, backupCommands()...)
}

// options are the flags of all commands; each command registers its own.
type options struct {
	keyFile, data, upload                  string
	yes, wait, newPassword                 bool
	passwordFile, licenseKeyFile           string
	cert, key                              string
	streams, expires                       string
	targetType, path, host, user, hostKey  string
	port, weekday, keep                    int
	media, locations, schedule, time, zone string
	statistics, playLog, auditLog          bool
	encrypted, changePassphrase            bool
	newKey, adopt, askPassword             bool
	passphraseFile, oldFile, emergencyFile string
}

func (o *options) register(fs *flag.FlagSet, name string) {
	switch name {
	case "key-file":
		fs.StringVar(&o.keyFile, name, "", "")
	case "data":
		fs.StringVar(&o.data, name, "", "")
		fs.StringVar(&o.data, "d", "", "")
	case "upload":
		fs.StringVar(&o.upload, name, "", "")
	case "yes":
		fs.BoolVar(&o.yes, name, false, "")
	case "wait":
		fs.BoolVar(&o.wait, name, false, "")
	case "new-password":
		fs.BoolVar(&o.newPassword, name, false, "")
	case "password-file":
		fs.StringVar(&o.passwordFile, name, "", "")
	case "license-key-file":
		fs.StringVar(&o.licenseKeyFile, name, "", "")
	case "cert":
		fs.StringVar(&o.cert, name, "", "")
	case "key":
		fs.StringVar(&o.key, name, "", "")
	case "streams":
		fs.StringVar(&o.streams, name, "", "")
	case "expires":
		fs.StringVar(&o.expires, name, "", "")
	case "target":
		fs.StringVar(&o.targetType, name, "", "")
	case "path":
		fs.StringVar(&o.path, name, "", "")
	case "host":
		fs.StringVar(&o.host, name, "", "")
	case "port":
		fs.IntVar(&o.port, name, 0, "")
	case "user":
		fs.StringVar(&o.user, name, "", "")
	case "host-key":
		fs.StringVar(&o.hostKey, name, "", "")
	case "media":
		fs.StringVar(&o.media, name, "", "")
	case "locations":
		fs.StringVar(&o.locations, name, "", "")
	case "statistics":
		fs.BoolVar(&o.statistics, name, false, "")
	case "play-log":
		fs.BoolVar(&o.playLog, name, false, "")
	case "audit-log":
		fs.BoolVar(&o.auditLog, name, false, "")
	case "schedule":
		fs.StringVar(&o.schedule, name, "", "")
	case "time":
		fs.StringVar(&o.time, name, "", "")
	case "weekday":
		fs.IntVar(&o.weekday, name, 0, "")
	case "timezone":
		fs.StringVar(&o.zone, name, "", "")
	case "keep":
		fs.IntVar(&o.keep, name, 0, "")
	case "encrypted":
		fs.BoolVar(&o.encrypted, name, false, "")
	case "change-passphrase":
		fs.BoolVar(&o.changePassphrase, name, false, "")
	case "new-key":
		fs.BoolVar(&o.newKey, name, false, "")
	case "adopt":
		fs.BoolVar(&o.adopt, name, false, "")
	case "ask-password":
		fs.BoolVar(&o.askPassword, name, false, "")
	case "passphrase-file":
		fs.StringVar(&o.passphraseFile, name, "", "")
	case "old-passphrase-file":
		fs.StringVar(&o.oldFile, name, "", "")
	case "emergency-key-file":
		fs.StringVar(&o.emergencyFile, name, "", "")
	default:
		panic("unknown flag " + name)
	}
}

func (c *cli) globals(fs *flag.FlagSet, lang *string) {
	fs.StringVar(&c.url, "url", c.url, "")
	fs.StringVar(&c.fingerprint, "fingerprint", c.fingerprint, "")
	fs.StringVar(&c.configFile, "config", c.configFile, "")
	fs.BoolVar(&c.json, "json", c.json, "")
	fs.StringVar(lang, "lang", *lang, "")
}

func newFlagSet() *flag.FlagSet {
	fs := flag.NewFlagSet("tonveil", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

// parse takes flags before and after the arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		rest := fs.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		// After "--" everything is an argument.
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(positional, rest...), nil
		}
		positional, args = append(positional, rest[0]), rest[1:]
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdin io.Reader, stdout, stderr io.Writer) int {
	c := &cli{ctx: ctx, getenv: getenv, stdin: stdin, in: bufio.NewReader(stdin), out: stdout, info: stderr}
	var lang string
	first := newFlagSet()
	c.globals(first, &lang)
	parseErr := first.Parse(args)
	c.lang = language(lang, getenv)
	if errors.Is(parseErr, flag.ErrHelp) {
		c.help(c.out, "")
		return 0
	}
	if parseErr != nil {
		c.say(i18n.CtlError, parseErr)
		return 2
	}
	rest := first.Args()
	if len(rest) == 0 {
		c.help(c.info, "")
		return 2
	}
	if rest[0] == "help" {
		c.help(c.out, strings.Join(rest[1:], " "))
		return 0
	}

	var found *command
	words := 1
	for _, cmd := range commands() {
		if cmd.group != rest[0] {
			continue
		}
		if cmd.verb == "" {
			found, words = &cmd, 1
			break
		}
		if len(rest) > 1 && cmd.verb == rest[1] {
			found, words = &cmd, 2
			break
		}
	}
	if found == nil {
		if isGroup(rest[0]) {
			c.help(c.info, rest[0])
			return 2
		}
		c.say(i18n.CtlUnknownCommand, rest[0])
		return 2
	}

	o := &options{}
	fs := newFlagSet()
	c.globals(fs, &lang)
	for _, name := range found.flags {
		o.register(fs, name)
	}
	positional, err := parse(fs, rest[words:])
	c.lang = language(lang, getenv)
	if errors.Is(err, flag.ErrHelp) {
		c.help(c.out, found.name())
		return 0
	}
	if err == nil && (len(positional) < found.min || (found.max >= 0 && len(positional) > found.max)) {
		err = errors.New(c.text(i18n.CtlArgumentCount))
	}
	if err != nil {
		c.say(i18n.CtlUsageError, err, found.usage())
		return 2
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	if err := found.run(c, input{args: positional, o: o, set: set}); err != nil {
		var usage *usageError
		if errors.As(err, &usage) {
			c.say(i18n.CtlUsageError, usage.reason, found.usage())
			return 2
		}
		c.say(i18n.CtlError, c.message(err))
		return 1
	}
	return 0
}

// runVersion says which version this program is; no server is needed.
func runVersion(c *cli, _ input) error {
	_, err := fmt.Fprintln(c.out, "tonveil", version)
	return err
}

func language(flagValue string, getenv func(string) string) i18n.Lang {
	lang, err := utils.LoadLanguage(flagValue, getenv)
	if err != nil {
		return i18n.Default
	}
	return lang
}

func isGroup(name string) bool {
	for _, g := range groups {
		if g.name == name {
			return true
		}
	}
	return false
}

// help prints all commands, or those of one group or command.
func (c *cli) help(w io.Writer, topic string) {
	all := commands()
	group, _, _ := strings.Cut(topic, " ")
	if !isGroup(group) {
		group = ""
		fmt.Fprintln(w, c.text(i18n.CtlUsage))
	}
	said := i18n.Key("")
	for _, g := range groups {
		if group != "" && g.name != group {
			continue
		}
		if g.summary != said {
			said = g.summary
			fmt.Fprintf(w, "\n%s\n", c.text(said))
		}
		for _, cmd := range all {
			if cmd.group != g.name {
				continue
			}
			line := "  tonveil " + cmd.usage()
			for _, f := range cmd.flags {
				// The long forms of api and backup are in the usage already.
				if !strings.Contains(cmd.args, "--"+f) && f != "data" && f != "upload" {
					line += " [--" + f + "]"
				}
			}
			fmt.Fprintln(w, line)
		}
	}
	fmt.Fprintf(w, "\n%s\n", c.text(i18n.CtlUsageHint))
}
