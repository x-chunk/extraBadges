package httpapi

import (
	"net/http"

	"go.mauve.xchunk.org/orbit/internal/httpx"
	"go.mauve.xchunk.org/orbit/internal/settings"
)

func (s *server) listFeatures(w http.ResponseWriter, r *http.Request) error {
	features, err := s.settings.Features(r.Context())
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, map[string]any{"features": features})
}

func (s *server) putFeature(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		settings.Switch
		Enabled *bool `json:"enabled"` // shadows Switch.Enabled to tell false from missing
	}
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &req); err != nil {
		return err
	}
	if req.Enabled == nil {
		return httpx.InvalidRequest("enabled: required")
	}
	f := req.Switch
	f.Enabled = *req.Enabled
	if err := s.settings.SetFeature(r.Context(), r.PathValue("feature_id"), f); err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, f)
}

func (s *server) deleteFeature(w http.ResponseWriter, r *http.Request) error {
	if err := s.settings.ResetFeature(r.Context(), r.PathValue("feature_id")); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *server) getClientVersions(w http.ResponseWriter, r *http.Request) error {
	v, err := s.settings.ClientVersions(r.Context())
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, v)
}

func (s *server) putClientVersions(w http.ResponseWriter, r *http.Request) error {
	var v settings.ClientVersions
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &v); err != nil {
		return err
	}
	if err := s.settings.SetClientVersions(r.Context(), v); err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, v)
}
