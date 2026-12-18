// Package config loads the app configuration from
// $XDG_CONFIG_HOME/spotify-go/config.json, creating it with defaults.
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

type Config struct {
	DeviceName   string `json:"device_name"`
	AudioBackend string `json:"audio_backend"` // pulseaudio | alsa | pipe
	AudioDevice  string `json:"audio_device"`
	Bitrate      int    `json:"bitrate"` // 96 | 160 | 320
	Normalise    bool   `json:"normalise"`
	Zeroconf     bool   `json:"zeroconf"` // show up as a Spotify Connect device on the LAN
	MPRIS        bool   `json:"mpris"`
	CacheSizeMB  int64  `json:"cache_size_mb"`
	LogLevel     string `json:"log_level"`    // debug | info | warn | error
	ColorScheme  string `json:"color_scheme"` // system | light | dark

	// Spotify developer app used for search/library (api.spotify.com).
	// Create one at https://developer.spotify.com/dashboard with redirect URI
	// http://127.0.0.1:<web_api_port>/callback and paste the client id here
	// (or enter it in the app's setup screen).
	WebAPIClientID string `json:"web_api_client_id"`
	WebAPIPort     int    `json:"web_api_port"`

	// Derived paths (not persisted).
	Dir       string `json:"-"`
	StatePath string `json:"-"`
	CacheDir  string `json:"-"`
	ImageDir  string `json:"-"`
	APIDir    string `json:"-"`
	TokenPath string `json:"-"`
	Path      string `json:"-"`
}

func Default() Config {
	return Config{
		DeviceName:   "spotify-go",
		AudioBackend: "pulseaudio",
		AudioDevice:  "default",
		Bitrate:      320,
		Normalise:    true,
		Zeroconf:     false,
		MPRIS:        true,
		CacheSizeMB:  1024,
		LogLevel:     "info",
		ColorScheme:  "system",
		WebAPIPort:   8898,
	}
}

// Load reads (or creates) the config file.
func Load() (Config, error) {
	cfg := Default()

	confRoot, err := os.UserConfigDir()
	if err != nil {
		return cfg, err
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil {
		return cfg, err
	}
	cfg.Dir = filepath.Join(confRoot, "spotify-go")
	cfg.StatePath = filepath.Join(cfg.Dir, "state.json")
	cfg.CacheDir = filepath.Join(cacheRoot, "spotify-go") // go-librespot appends "audio"
	cfg.ImageDir = filepath.Join(cacheRoot, "spotify-go", "images")
	cfg.APIDir = filepath.Join(cacheRoot, "spotify-go", "api")

	cfg.TokenPath = filepath.Join(cfg.Dir, "webapi-token.json")
	path := filepath.Join(cfg.Dir, "config.json")
	cfg.Path = path
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return cfg, err
		}
	case errors.Is(err, os.ErrNotExist):
		if err := os.MkdirAll(cfg.Dir, 0o700); err != nil {
			return cfg, err
		}
		out, _ := json.MarshalIndent(cfg, "", "  ")
		if err := os.WriteFile(path, out, 0o600); err != nil {
			return cfg, err
		}
	default:
		return cfg, err
	}
	if cfg.WebAPIPort == 0 {
		cfg.WebAPIPort = 8898
	}
	return cfg, nil
}

// Save writes the config back to disk.
func (c Config) Save() error {
	out, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(c.Path, out, 0o600)
}
