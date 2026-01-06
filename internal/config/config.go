package config

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	BotToken         string
	AllowedUserIDs   map[int64]struct{}
	PrivateChatOnly  bool
	Debug            bool
	LogUpdates       bool
	LogUpdatesFull   bool
	MakefilePath     string
	ActionBackend    string // "direct" or "sudo-wrapper"
	PiActionsCmd     string
	TransmissionURL  string
	TransmissionUser string
	TransmissionPass string
	MoviesDir        string
	SeriesDir        string
	MakeTimeout      time.Duration
	MetadataTimeout  time.Duration
}

func FromEnv() (Config, error) {
	var cfg Config

	cfg.BotToken = trimQuotes(strings.TrimSpace(os.Getenv("BOT_TOKEN")))
	if cfg.BotToken == "" {
		return Config{}, errors.New("BOT_TOKEN is required")
	}

	cfg.AllowedUserIDs = parseUserIDs(trimQuotes(strings.TrimSpace(os.Getenv("ALLOWED_USER_IDS"))))
	if len(cfg.AllowedUserIDs) == 0 {
		return Config{}, errors.New("ALLOWED_USER_IDS is required (comma-separated ints)")
	}

	cfg.PrivateChatOnly = parseBool(os.Getenv("PRIVATE_CHAT_ONLY"), true)
	cfg.Debug = parseBool(os.Getenv("DEBUG"), false)
	cfg.LogUpdates = parseBool(os.Getenv("LOG_UPDATES"), false)
	cfg.LogUpdatesFull = parseBool(os.Getenv("LOG_UPDATES_FULL"), false)

	cfg.MakefilePath = getenvDefault("MAKEFILE_PATH", "/home/carlosedm10/Makefile")
	cfg.ActionBackend = getenvDefault("ACTION_BACKEND", "sudo-wrapper")
	cfg.PiActionsCmd = getenvDefault("PI_ACTIONS_CMD", "/usr/local/bin/pi-actions")

	cfg.TransmissionURL = getenvDefault("TRANSMISSION_RPC_URL", "http://127.0.0.1:9091/transmission/rpc")
	cfg.TransmissionUser = getenvDefault("TRANSMISSION_RPC_USERNAME", "")
	cfg.TransmissionPass = getenvDefault("TRANSMISSION_RPC_PASSWORD", "")

	cfg.MoviesDir = getenvDefault("MOVIES_DIR", "/home/media/movies")
	cfg.SeriesDir = getenvDefault("SERIES_DIR", "/home/media/series")

	cfg.MakeTimeout = parseSeconds(getenvDefault("MAKE_TIMEOUT_SEC", "900"), 900) * time.Second
	cfg.MetadataTimeout = parseSeconds(getenvDefault("TORRENT_METADATA_TIMEOUT_SEC", "45"), 45) * time.Second

	if cfg.ActionBackend != "direct" && cfg.ActionBackend != "sudo-wrapper" {
		return Config{}, fmt.Errorf("ACTION_BACKEND must be 'direct' or 'sudo-wrapper'")
	}

	return cfg, nil
}

func getenvDefault(k, def string) string {
	v := trimQuotes(strings.TrimSpace(os.Getenv(k)))
	if v == "" {
		return def
	}
	return v
}

func parseBool(v string, def bool) bool {
	v = strings.TrimSpace(strings.ToLower(v))
	if v == "" {
		return def
	}
	switch v {
	case "1", "true", "yes", "y", "on":
		return true
	case "0", "false", "no", "n", "off":
		return false
	default:
		return def
	}
}

func parseSeconds(v string, def int) time.Duration {
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil || n <= 0 {
		n = def
	}
	return time.Duration(n)
}

func parseUserIDs(s string) map[int64]struct{} {
	out := map[int64]struct{}{}
	for _, part := range strings.Split(s, ",") {
		part = trimQuotes(strings.TrimSpace(part))
		if part == "" {
			continue
		}
		id, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			continue
		}
		out[id] = struct{}{}
	}
	return out
}

func trimQuotes(s string) string {
	s = strings.TrimSpace(s)
	if len(s) >= 2 {
		if (s[0] == '"' && s[len(s)-1] == '"') || (s[0] == '\'' && s[len(s)-1] == '\'') {
			return strings.TrimSpace(s[1 : len(s)-1])
		}
	}
	return s
}


