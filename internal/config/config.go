// Package config loads settings from the environment.
package config

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Addr            string
	DBPath          string
	ShutdownTimeout time.Duration
	AdminToken      string
	BotToken        string
	TokenTTL        time.Duration
	ClientTTL       time.Duration
	InitDataMaxAge  time.Duration
	MarkEmojiID     int64
	MarkText        string
	TrustedProxies  []netip.Prefix
	DisabledModules []string
	BackupMaxBytes  int
}

// maxBackupBytes is the most data that still fits, in base64 and with the rest
// of the envelope, into the 1 MiB body cap of PUT /v1/backup.
const maxBackupBytes = 765 << 10

func Load() (Config, error) {
	adminToken := os.Getenv("ORBIT_ADMIN_TOKEN")
	if adminToken == "" {
		return Config{}, errors.New("ORBIT_ADMIN_TOKEN is required")
	}
	botToken := os.Getenv("ORBIT_BOT_TOKEN")
	if botToken == "" {
		return Config{}, errors.New("ORBIT_BOT_TOKEN is required")
	}
	tokenTTL, err := duration("ORBIT_TOKEN_TTL", "720h")
	if err != nil {
		return Config{}, err
	}
	clientTTL, err := duration("ORBIT_CLIENTS_TTL", "720h")
	if err != nil {
		return Config{}, err
	}
	initDataMaxAge, err := duration("ORBIT_INITDATA_MAX_AGE", "24h")
	if err != nil {
		return Config{}, err
	}
	var markEmojiID int64
	if v := os.Getenv("ORBIT_CLIENTS_MARK_EMOJI_ID"); v != "" {
		if markEmojiID, err = strconv.ParseInt(v, 10, 64); err != nil || markEmojiID <= 0 {
			return Config{}, errors.New("ORBIT_CLIENTS_MARK_EMOJI_ID must be a positive integer")
		}
	}
	var trustedProxies []netip.Prefix
	for _, v := range list("ORBIT_TRUSTED_PROXIES") {
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return Config{}, fmt.Errorf("ORBIT_TRUSTED_PROXIES: %w", err)
		}
		trustedProxies = append(trustedProxies, p.Masked())
	}
	backupMaxBytes, err := strconv.Atoi(getenv("ORBIT_BACKUP_MAX_BYTES", "524288"))
	if err != nil || backupMaxBytes <= 0 || backupMaxBytes > maxBackupBytes {
		return Config{}, fmt.Errorf("ORBIT_BACKUP_MAX_BYTES must be an integer from 1 to %d", maxBackupBytes)
	}
	return Config{
		Addr:            getenv("ORBIT_ADDR", ":8080"),
		DBPath:          getenv("ORBIT_DB", "orbit.db"),
		ShutdownTimeout: 10 * time.Second,
		AdminToken:      adminToken,
		BotToken:        botToken,
		TokenTTL:        tokenTTL,
		ClientTTL:       clientTTL,
		InitDataMaxAge:  initDataMaxAge,
		MarkEmojiID:     markEmojiID,
		MarkText:        getenv("ORBIT_CLIENTS_MARK_TEXT", "Mauve user"),
		TrustedProxies:  trustedProxies,
		DisabledModules: list("ORBIT_DISABLED_MODULES"),
		BackupMaxBytes:  backupMaxBytes,
	}, nil
}

func duration(key, def string) (time.Duration, error) {
	d, err := time.ParseDuration(getenv(key, def))
	if err != nil {
		return 0, fmt.Errorf("%s: %w", key, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive", key)
	}
	return d, nil
}

// list splits a comma-separated variable, dropping empty items.
func list(key string) []string {
	var out []string
	for v := range strings.SplitSeq(os.Getenv(key), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func getenv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
