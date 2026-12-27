package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"golang.org/x/term"

	"github.com/Daries-info/Tonveil/pkg/backup"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// restoreFlags are the options of "server restore".
type restoreFlags struct {
	from, snapshot, passphraseFile, emergencyKeyFile string
	hostKey, passwordFile, keyFile                   string
	list, verify, force, yes, unencrypted            bool
}

func (f *restoreFlags) register(flags *flag.FlagSet) {
	flags.StringVar(&f.from, "from", "", "")
	flags.StringVar(&f.snapshot, "snapshot", "", "")
	flags.StringVar(&f.passphraseFile, "passphrase-file", "", "")
	flags.StringVar(&f.emergencyKeyFile, "emergency-key-file", "", "")
	flags.StringVar(&f.hostKey, "host-key", "", "")
	flags.StringVar(&f.passwordFile, "password-file", "", "")
	flags.StringVar(&f.keyFile, "key-file", "", "")
	flags.BoolVar(&f.list, "list", false, "")
	flags.BoolVar(&f.verify, "verify", false, "")
	flags.BoolVar(&f.force, "force", false, "")
	flags.BoolVar(&f.yes, "yes", false, "")
	flags.BoolVar(&f.unencrypted, "unencrypted", false, "")
}

// run restores, verifies or lists. Secrets come from a file or the terminal,
// never from the arguments.
func (f restoreFlags) run(ctx context.Context, cfg utils.Config, stdout io.Writer) error {
	input := bufio.NewReader(os.Stdin)
	ask := func(question string) bool {
		fmt.Fprint(stdout, question)
		answer, _ := input.ReadString('\n')
		answer = strings.ToLower(strings.TrimSpace(answer))
		return answer == "y" || answer == "yes" || answer == "j" || answer == "ja"
	}
	// secret asks on the terminal without showing what is typed, or reads a
	// line from stdin.
	secret := func(question string) (string, error) {
		fmt.Fprint(stdout, question)
		if fd := int(os.Stdin.Fd()); term.IsTerminal(fd) {
			typed, err := term.ReadPassword(fd)
			fmt.Fprintln(stdout)
			return string(typed), err
		}
		line, err := input.ReadString('\n')
		if errors.Is(err, io.EOF) && line != "" {
			err = nil
		}
		return strings.TrimRight(line, "\r\n"), err
	}
	options := backup.RestoreOptions{
		Database: cfg, MediaDir: cfg.MediaDir, BackupDir: cfg.BackupDir,
		Path: f.from, Snapshot: f.snapshot, Force: f.force, Out: stdout, Lang: cfg.Lang,
		AllowUnencrypted: f.unencrypted,
		Confirm:          func(question string) bool { return f.yes || ask(question) },
		Passphrase: func() (string, error) {
			if f.passphraseFile != "" {
				return secretFile(f.passphraseFile)
			}
			return secret(cfg.Lang.T(i18n.CLIRestorePassphrase))
		},
		HostKey: f.hostKey,
		Password: func(account string) (string, error) {
			if f.passwordFile != "" {
				return secretFile(f.passwordFile)
			}
			return secret(cfg.Lang.T(i18n.CLIRestorePassword, account))
		},
		// Who the server is, is never taken for granted, not even with -yes.
		ConfirmHostKey: func(server string, key backup.HostKey) bool {
			return ask(cfg.Lang.T(i18n.CLIRestoreHostKey, server, key.Fingerprint, key.Type))
		},
	}
	if f.keyFile != "" {
		key, err := os.ReadFile(f.keyFile)
		if err != nil {
			return err
		}
		options.PrivateKey = string(key)
	}
	if f.emergencyKeyFile != "" {
		key, err := secretFile(f.emergencyKeyFile)
		if err != nil {
			return err
		}
		options.EmergencyKey = key
	}
	switch {
	case f.list:
		return backup.List(ctx, options)
	case f.verify:
		return backup.Verify(ctx, options)
	}
	return backup.Restore(ctx, options)
}

func secretFile(name string) (string, error) {
	data, err := os.ReadFile(name)
	return strings.TrimRight(string(data), "\r\n"), err
}

// message is an error in the system language.
func message(lang i18n.Lang, err error) string {
	var refused *backup.Error
	if errors.As(err, &refused) {
		return lang.T(refused.Key, refused.Args...)
	}
	return translate(lang, err)
}
