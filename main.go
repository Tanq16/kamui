package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/charmbracelet/x/term"

	"github.com/Tanq16/kamui/internal/app"
)

var Version = "dev-build"

func main() {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	configDir := flag.String("config", filepath.Join(home, ".config", "kamui"), "Directory holding config.json, kamui.snapshot, and lists")
	listen := flag.String("listen", "127.0.0.1:8053", "Web UI and API listen address")
	dns := flag.String("dns", "0.0.0.0:53", "DNS listen address for UDP and TCP")
	debug := flag.Bool("debug", false, "Log at debug level")
	flag.Parse()

	setupLogs(*debug)
	slog.Info("starting", "version", Version, "config", *configDir)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := app.Run(ctx, app.Config{DNSAddr: *dns, HTTPAddr: *listen, DataDir: *configDir, Version: Version}); err != nil {
		slog.Error("kamui stopped", "err", err)
		os.Exit(1)
	}
}

func setupLogs(debug bool) {
	opts := &slog.HandlerOptions{Level: slog.LevelInfo}
	if debug {
		opts.Level = slog.LevelDebug
	}
	var handler slog.Handler = slog.NewJSONHandler(os.Stderr, opts)
	if term.IsTerminal(os.Stderr.Fd()) {
		handler = slog.NewTextHandler(os.Stderr, opts)
	}
	slog.SetDefault(slog.New(handler))
}
