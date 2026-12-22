package httpapi

import (
	"net/http"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

type initDataRequest struct {
	InitData string `json:"init_data"`
}

// registerClient marks the verified user as running the client.
func (h *Handler) registerClient(w http.ResponseWriter, r *http.Request) error {
	id, err := h.verifiedUser(w, r)
	if err != nil {
		return err
	}
	if err := h.clients.Touch(r.Context(), id, h.now()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// hideClient hides the verified user's client mark until they register again.
func (h *Handler) hideClient(w http.ResponseWriter, r *http.Request) error {
	id, err := h.verifiedUser(w, r)
	if err != nil {
		return err
	}
	if err := h.clients.Hide(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// verifiedUser takes the user ID only from Telegram-signed initData.
func (h *Handler) verifiedUser(w http.ResponseWriter, r *http.Request) (int64, error) {
	var req initDataRequest
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &req); err != nil {
		return 0, err
	}
	id, err := h.verifyInitData(req.InitData)
	if err != nil {
		return 0, httpx.InvalidInitData()
	}
	return id, nil
}
