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
	CacheTTL        time.Duration
	ShutdownTimeout time.Duration
	AdminToken      string
	BotToken        string
	ClientTTL       time.Duration
	InitDataMaxAge  time.Duration
	MarkEmojiID     int64
	MarkText        string
	TrustedProxies  []netip.Prefix
}

func Load() (Config, error) {
	ttl, err := time.ParseDuration(getenv("ORBIT_CACHE_TTL", "5m"))
	if err != nil {
		adminToken := os.Getenv("ORBIT_ADMIN_TOKEN")
		if adminToken == "" {
			return Config{}, errors.New("ORBIT_ADMIN_TOKEN is required")
		}
		return Config{}, fmt.Errorf("ORBIT_CACHE_TTL: %w", err)
	}
	adminToken := os.Getenv("ORBIT_ADMIN_TOKEN")
	if adminToken == "" {
		return Config{}, errors.New("ORBIT_ADMIN_TOKEN is required")
	}
	botToken := os.Getenv("ORBIT_BOT_TOKEN")
	if botToken == "" {
		return Config{}, errors.New("ORBIT_BOT_TOKEN is required")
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
	for _, v := range strings.Split(os.Getenv("ORBIT_TRUSTED_PROXIES"), ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		p, err := netip.ParsePrefix(v)
		if err != nil {
			return Config{}, fmt.Errorf("ORBIT_TRUSTED_PROXIES: %w", err)
		}
		trustedProxies = append(trustedProxies, p.Masked())
	}
	return Config{
		Addr:            getenv("ORBIT_ADDR", ":8080"),
		DBPath:          getenv("ORBIT_DB", "orbit.db"),
		CacheTTL:        ttl,
		ShutdownTimeout: 10 * time.Second,
		AdminToken:      adminToken,
		BotToken:        botToken,
		ClientTTL:       clientTTL,
		InitDataMaxAge:  initDataMaxAge,
		MarkEmojiID:     markEmojiID,
		MarkText:        getenv("ORBIT_CLIENTS_MARK_TEXT", "exteraless user"),
		TrustedProxies:  trustedProxies,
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

func getenv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}
