package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

const (
	configRefreshSeconds  = 3600
	lookupCacheTTLSeconds = 600
)

type lookupConfig struct {
	MaxIDs          int `json:"max_ids"`
	CacheTTLSeconds int `json:"cache_ttl_seconds"`
}

type configResponse struct {
	Modules                map[string]any `json:"modules"`
	RefreshIntervalSeconds int            `json:"refresh_interval_seconds"`
	Lookup                 lookupConfig   `json:"lookup"`
}

// config is the client's view of the server, the same for every caller.
func (s *server) config(w http.ResponseWriter, r *http.Request) error {
	resp := configResponse{
		Modules:                make(map[string]any, len(s.Modules)),
		RefreshIntervalSeconds: configRefreshSeconds,
		Lookup:                 lookupConfig{MaxIDs: maxLookupIDs, CacheTTLSeconds: lookupCacheTTLSeconds},
	}
	for _, m := range s.Modules {
		entry := map[string]any{"version": m.Version()}
		maps.Copy(entry, m.Config())
		resp.Modules[m.ID()] = entry
	}

	// Map keys are encoded in order, so equal configs have equal tags.
	body, err := json.Marshal(resp)
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:8]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, max-age=300")
	if httpx.NotModified(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return nil
	}
	return httpx.WriteJSON(w, http.StatusOK, json.RawMessage(body))
}
