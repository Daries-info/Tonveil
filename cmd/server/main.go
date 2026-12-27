// Command server is the Tonveil streaming server.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/Daries-info/Tonveil/pkg/api"
	"github.com/Daries-info/Tonveil/pkg/api/auth"
	"github.com/Daries-info/Tonveil/pkg/autodj"
	"github.com/Daries-info/Tonveil/pkg/backup"
	"github.com/Daries-info/Tonveil/pkg/geoip"
	"github.com/Daries-info/Tonveil/pkg/library"
	"github.com/Daries-info/Tonveil/pkg/listener"
	"github.com/Daries-info/Tonveil/pkg/stats"
	"github.com/Daries-info/Tonveil/pkg/storage"
	"github.com/Daries-info/Tonveil/pkg/stream"
	"github.com/Daries-info/Tonveil/pkg/stream/audio"
	"github.com/Daries-info/Tonveil/pkg/stream/ingest"
	"github.com/Daries-info/Tonveil/pkg/utils"
	"github.com/Daries-info/Tonveil/pkg/utils/i18n"
)

// version is set when the program is built.
var version = "dev"

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	command := ""
	if len(args) > 0 {
		command, args = args[0], args[1:]
	}
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	langFlag := flags.String("lang", "", "")
	bind := flags.String("bind", "", "")
	var restore restoreFlags
	if command == "restore" {
		restore.register(flags)
	}
	parseErr := flags.Parse(args)

	lang, err := utils.LoadLanguage(*langFlag, getenv)
	if err != nil {
		fmt.Fprintln(stderr, translate(lang, err))
		return 2
	}
	if parseErr != nil || flags.NArg() > 0 || (command != "serve" && command != "reset-admin" && command != "restore") {
		fmt.Fprintln(stderr, lang.T(i18n.CLIUsage))
		return 2
	}

	cfg, err := utils.LoadConfig(getenv)
	if err != nil {
		fmt.Fprintln(stderr, translate(lang, err))
		return 2
	}
	cfg.Lang, cfg.Bind = lang, *bind

	logger := slog.New(slog.NewTextHandler(stderr, nil))
	// Before the database is opened: that would migrate the current one.
	if command == "restore" {
		if err := restore.run(ctx, cfg, stdout); err != nil {
			fmt.Fprintln(stderr, message(lang, err))
			return 1
		}
		return 0
	}
	store, err := storage.Open(ctx, cfg.DSN())
	if err != nil {
		logger.Error(lang.T(i18n.LogFailed), "error", err)
		return 1
	}
	defer store.Close()

	if command == "reset-admin" {
		err = resetAdmin(ctx, store, lang, stdout)
	} else {
		err = serve(ctx, store, cfg, logger)
	}
	if err != nil {
		logger.Error(lang.T(i18n.LogFailed), "error", err)
		return 1
	}
	return 0
}

func translate(lang i18n.Lang, err error) string {
	var known *i18n.Error
	if errors.As(err, &known) {
		return lang.T(known.Key, known.Args...)
	}
	return err.Error()
}

func serve(ctx context.Context, store *storage.Store, cfg utils.Config, logger *slog.Logger) error {
	logger.Info(cfg.Lang.T(i18n.LogVersion), "version", version)
	hub, certs := utils.NewHub(), &utils.CertHolder{}
	// The engine reads the settings through the API server, which exists
	// before any stream starts.
	var server *api.Server
	settings := func() storage.Settings { return server.Settings() }
	djs, err := ingest.New(ingest.Options{Store: store, Certs: certs, Lang: cfg.Lang, Logger: logger, Settings: settings})
	if err != nil {
		return err
	}
	var dj *autodj.Service
	titles := library.New(library.Options{
		Store: store, Hub: hub, Logger: logger, Lang: cfg.Lang,
		MediaDir: cfg.MediaDir, CacheDir: cfg.CacheDir,
		OnChange: func() { dj.Changed() },
	})
	dj = autodj.New(autodj.Options{Store: store, Files: titles, Hub: hub, Logger: logger, Lang: cfg.Lang})
	if err := titles.Start(); err != nil {
		return err
	}
	// Runs after the streams ended, which still play from the library.
	defer titles.Close()
	safe := backup.New(backup.Options{
		Store: store, Database: cfg, Library: titles, Dir: cfg.BackupDir, MediaDir: cfg.MediaDir,
		Hub: hub, Logger: logger, Lang: cfg.Lang,
	})
	// Ends before the library and the database close.
	defer safe.Close()
	safe.Start()
	go dj.Prune(ctx)
	countries := geoip.New(geoip.Options{Store: store, Lang: cfg.Lang, Logger: logger})
	if err := countries.Start(ctx); err != nil {
		return err
	}
	defer countries.Close()
	numbers := stats.New(stats.Options{Store: store, Lang: cfg.Lang, Logger: logger, Country: countries.Country})
	// Ready before the first listener port opens.
	if err := numbers.Start(ctx); err != nil {
		return err
	}
	// Writes what is left, after the streams ended and before the database closes.
	defer numbers.Close()
	count := func(id uuid.UUID, v audio.Variant, address, userAgent string) listener.Counter {
		return numbers.Listen(id, v.Format, v.Kbit, address, userAgent)
	}
	engine := stream.New(stream.Options{
		Store: store, Hub: hub, Lang: cfg.Lang, Logger: logger, Bind: cfg.Bind, Settings: settings,
		AutoDJ:   dj,
		DJ:       djs.Serve,
		Listener: listener.New(listener.Options{Certs: certs, Lang: cfg.Lang, Logger: logger, Count: count}).Serve,
	})
	// Streams end before the database closes; whether they run is kept.
	defer engine.Close()

	server, err = api.New(ctx, api.Options{
		Version: version,
		Store:   store, Config: cfg, Logger: logger, Runtime: engine, Hub: hub, Certs: certs,
		Library: titles, AutoDJ: dj, GeoIP: countries, Backup: safe,
	})
	if err != nil {
		return err
	}
	super, err := store.IsSuperuser(ctx)
	if err != nil {
		return err
	}
	if super {
		logger.Warn(cfg.Lang.T(i18n.LogSuperuser))
	}
	if cfg.AdminKey == "" {
		exists, err := store.ActiveAdminExists(ctx)
		if err != nil {
			return err
		}
		if !exists {
			logger.Warn(cfg.Lang.T(i18n.LogNoAdmin))
		}
	}
	apiPort, err := net.Listen("tcp", net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.APIPort)))
	if err != nil {
		return err
	}
	// The API port is open first, so a stream can never take it.
	if err := engine.Restore(ctx); err != nil {
		_ = apiPort.Close()
		return err
	}
	return server.Serve(ctx, apiPort)
}

// resetAdmin is the way back in when no admin key is left.
func resetAdmin(ctx context.Context, store *storage.Store, lang i18n.Lang, stdout io.Writer) error {
	secret, prefix, hash, err := auth.NewKey()
	if err != nil {
		return err
	}
	err = store.InTx(ctx, func(q storage.Queries) error {
		key, err := q.InsertKey(ctx, storage.APIKey{
			Name:       "reset-admin " + time.Now().UTC().Format(time.DateOnly),
			Role:       storage.RoleAdmin,
			Prefix:     prefix,
			AllStreams: true,
		}, hash)
		if err != nil {
			return err
		}
		return q.AddAudit(ctx, storage.AuditEntry{
			ActorName:    "command line",
			Action:       "key.create",
			ResourceType: "key",
			ResourceID:   key.ID.String(),
			Changes:      map[string]any{"after": key},
		})
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s\n%s\n", lang.T(i18n.CLIAdminCreated), secret)
	return nil
}
