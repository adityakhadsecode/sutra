// Command sutra is the one Sutra binary.
//
//	sutra server    run the server (applies migrations first)
//	sutra migrate   apply database migrations and exit
//	sutra verify-payloads [-ns NAME] [-json] [-concurrency N]
//	                list stored payload references whose GCS object is missing (after a restore)
//	sutra version
//	sutra help | -h | --help
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata" // timezone data for schedules, so the binary works on images without tzdata

	"github.com/debrajrout/sutra/internal/config"
	"github.com/debrajrout/sutra/internal/payload"
	"github.com/debrajrout/sutra/internal/payloadgc"
	"github.com/debrajrout/sutra/internal/server"
	"github.com/debrajrout/sutra/internal/store"
)

var version = "dev"

type verifyPayloadsOptions struct {
	ns          string
	asJSON      bool
	concurrency int
}

func main() {
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	var verifyOpts verifyPayloadsOptions
	switch os.Args[1] {
	case "help", "-h", "--help":
		usage(os.Stdout)
		return
	case "version":
		fmt.Println(version)
		return
	case "server":
		if parseCommandFlags("server", "sutra server", "Run the server (applies migrations first).", os.Args[2:], nil) {
			return
		}
	case "migrate":
		if parseCommandFlags("migrate", "sutra migrate", "Apply database migrations and exit.", os.Args[2:], nil) {
			return
		}
	case "verify-payloads":
		if parseCommandFlags(
			"verify-payloads",
			"sutra verify-payloads [-ns NAME] [-json] [-concurrency N]",
			"Check for missing stored payload objects.",
			os.Args[2:],
			func(fs *flag.FlagSet) {
				fs.StringVar(&verifyOpts.ns, "ns", "", "only this namespace (default: all)")
				fs.BoolVar(&verifyOpts.asJSON, "json", false, "print the result as JSON")
				fs.IntVar(&verifyOpts.concurrency, "concurrency", 16, "object checks at once")
			},
		) {
			return
		}
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(2)
	}
	log := newLogger(cfg.LogLevel)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch os.Args[1] {
	case "server":
		server.Version = version
		err = server.Run(ctx, cfg, log)
	case "migrate":
		err = migrate(ctx, cfg, log)
	case "verify-payloads":
		var missing bool
		missing, err = verifyPayloads(ctx, cfg, verifyOpts)
		if err == nil && missing {
			os.Exit(1)
		}
	}
	if err != nil {
		log.Error("exit", "error", err)
		os.Exit(1)
	}
}

// parseCommandFlags parses flags for a subcommand before server settings are
// loaded. It prints command help to stdout and returns true for -h/--help, and
// exits with code 2 on unknown flags or unexpected positional arguments.
func parseCommandFlags(name, synopsis, summary string, args []string, register func(*flag.FlagSet)) bool {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	if register != nil {
		register(fs)
	}
	writeHelp := func(w io.Writer) {
		fmt.Fprintf(w, "usage: %s\n\n%s\n", synopsis, summary)
		hasFlags := false
		fs.VisitAll(func(*flag.Flag) { hasFlags = true })
		if hasFlags {
			fmt.Fprintln(w, "\noptions:")
			fs.SetOutput(w)
			fs.PrintDefaults()
		}
	}
	err := fs.Parse(args)
	if errors.Is(err, flag.ErrHelp) {
		writeHelp(os.Stdout)
		return true
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", name, err)
		writeHelp(os.Stderr)
		os.Exit(2)
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q\n", name, fs.Arg(0))
		writeHelp(os.Stderr)
		os.Exit(2)
	}
	return false
}

func migrate(ctx context.Context, cfg config.Config, log *slog.Logger) error {
	db, err := store.Open(ctx, cfg.DatabaseURL, 2, cfg.DBNamespaceLockMaxConns)
	if err != nil {
		return err
	}
	defer db.Close()
	applied, err := db.MigrateWith(ctx, store.MigrateOptions{Log: log})
	log.Info("migrations applied", "count", len(applied), "versions", applied)
	return err
}

func newLogger(level string) *slog.Logger {
	var l slog.Level
	_ = l.UnmarshalText([]byte(level))
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: l}))
}

func usage(w io.Writer) {
	fmt.Fprintln(w, `usage: sutra <command> [options]

commands:
  server                                               Run the server (applies migrations first).
  migrate                                              Apply database migrations and exit.
  verify-payloads [-ns NAME] [-json] [-concurrency N]     Check for missing stored payload objects.
  version                                              Print the Sutra version.
  help | -h | --help                                    Show this help.`)
}

// verifyPayloads checks that every stored payload reference has its GCS object
// (docs/guides/restore-runbook.md). It only reads. Exit code 1 = some are missing.
func verifyPayloads(ctx context.Context, cfg config.Config, opts verifyPayloadsOptions) (missing bool, err error) {
	if cfg.GCSBucket == "" {
		return false, fmt.Errorf("SUTRA_GCS_BUCKET is not set: there are no payload objects to check")
	}
	db, err := store.Open(ctx, cfg.DatabaseURL, int32(opts.concurrency+2), cfg.DBNamespaceLockMaxConns)
	if err != nil {
		return false, err
	}
	defer db.Close()
	payloads, err := payload.New(ctx, cfg.GCSBucket, cfg.PayloadInlineMax, cfg.PayloadMax)
	if err != nil {
		return false, err
	}
	payloads.Compress = cfg.PayloadCompression == payload.CompressionZstd
	defer payloads.Close()
	res, err := payloadgc.Verify(ctx, db, payloads, opts.ns, opts.concurrency, func(r payloadgc.VerifyResult) {
		if !opts.asJSON {
			fmt.Fprintf(os.Stderr, "... %d references, %d objects checked, %d missing\n", r.Refs, r.Objects, len(r.Missing))
		}
	})
	if err != nil {
		return false, err
	}
	if opts.asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return len(res.Missing) > 0, enc.Encode(res)
	}
	for _, m := range res.Missing {
		fmt.Printf("MISSING ns=%s workflow=%s run=%s at=%s object=%s\n", m.NS, m.WorkflowID, m.RunID, m.Where, m.Object)
	}
	fmt.Printf("checked %d references (%d objects) in %s: %d missing, %d could not be checked\n",
		res.Refs, res.Objects, res.Duration.Round(time.Millisecond), len(res.Missing), res.Errors)
	return len(res.Missing) > 0, nil
}
