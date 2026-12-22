package httpapi

import (
	"net/http"
	"time"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// login trades Telegram initData for an Orbit token. A client that renews
// sends its old token along, and the new one replaces it.
func (s *server) login(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		InitData string `json:"init_data"`
	}
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &req); err != nil {
		return err
	}
	if req.InitData == "" {
		return httpx.InvalidRequest("init_data: required")
	}
	userID, err := s.VerifyInitData(req.InitData)
	if err != nil {
		return httpx.InvalidInitData()
	}
	token, expires, err := s.tokens.Issue(r.Context(), userID, bearer(r))
	if err != nil {
		return err
	}
	return httpx.WriteJSON(w, http.StatusOK, struct {
		Token     string    `json:"token"`
		UserID    int64     `json:"user_id"`
		ExpiresAt time.Time `json:"expires_at"`
	}{token, userID, expires})
}

// logout revokes the token of this request.
func (s *server) logout(w http.ResponseWriter, r *http.Request) error {
	if err := s.tokens.Revoke(r.Context(), bearer(r)); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
