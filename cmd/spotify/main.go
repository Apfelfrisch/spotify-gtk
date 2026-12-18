// Command spotify is a lightweight native Spotify client: go-librespot for
// playback, GTK 4 and libadwaita for the UI. Requires Spotify Premium.
package main

import (
	"flag"
	"fmt"
	"log/slog"
	"os"

	"github.com/nils/spotify/internal/backend"
	"github.com/nils/spotify/internal/config"
	"github.com/nils/spotify/internal/diskcache"
	"github.com/nils/spotify/internal/images"
	"github.com/nils/spotify/internal/ui"
)

const (
	imageCacheSize = 300 << 20
	apiCacheSize   = 100 << 20
)

func main() {
	resetLogin := flag.Bool("reset-login", false, "forget the stored Spotify login and exit")
	logLevel := flag.String("log-level", "", "debug|info|warn|error (overrides config)")
	noBrowser := flag.Bool("no-browser", false, "do not open the login page in a browser automatically")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: %s [flags] [spotify:uri]\n\nAn optional Spotify URI (track, album, playlist, artist) is played once the player is ready.\n\n", os.Args[0])
		flag.PrintDefaults()
	}
	flag.Parse()
	startURI := flag.Arg(0)

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "config:", err)
		os.Exit(1)
	}
	if *logLevel != "" {
		cfg.LogLevel = *logLevel
	}

	var lvl slog.Level
	if err := lvl.UnmarshalText([]byte(cfg.LogLevel)); err != nil {
		lvl = slog.LevelInfo
	}
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: lvl}))
	slog.SetDefault(logger)

	if *resetLogin {
		if err := backend.ClearCredentials(cfg.StatePath); err != nil {
			logger.Error("reset login", "error", err)
			os.Exit(1)
		}
		fmt.Println("stored login removed:", cfg.StatePath)
		return
	}

	imageStore := diskcache.New(cfg.ImageDir, imageCacheSize)
	apiStore := diskcache.New(cfg.APIDir, apiCacheSize)
	go imageStore.Prune()
	go apiStore.Prune()
	app := ui.New(logger, images.New(imageStore), apiStore)
	app.AutoOpenBrowser = !*noBrowser

	be, err := backend.New(backend.Options{
		DeviceName:   cfg.DeviceName,
		AudioBackend: cfg.AudioBackend,
		AudioDevice:  cfg.AudioDevice,
		Bitrate:      cfg.Bitrate,
		Normalise:    cfg.Normalise,
		Zeroconf:     cfg.Zeroconf,
		MPRIS:        cfg.MPRIS,
		StatePath:    cfg.StatePath,
		CacheDir:     cfg.CacheDir,
		CacheSize:    cfg.CacheSizeMB << 20,
		Logger:       logger,
		OnLoginURL:   app.LoginURL,
	})
	if err != nil {
		logger.Error("backend", "error", err)
		os.Exit(1)
	}
	app.SetBackend(be)
	app.SetConfig(&cfg)
	app.StartURI = startURI

	go func() {
		if err := be.Run(app.Context()); err != nil {
			logger.Error("player exited", "error", err)
		}
	}()

	os.Exit(app.Run())
}
