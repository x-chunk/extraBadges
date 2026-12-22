package httpapi

import (
	"net/http"

	"go.mauve.xchunk.org/orbit/internal/httpx"
)

// maxLookupIDs caps how many users a single lookup may ask about.
const maxLookupIDs = 100

// lookup merges what every module shows about a batch of users. Users with
// nothing to show are left out. The IDs are never logged or counted: they
// reveal whose profiles the caller is viewing.
func (s *server) lookup(w http.ResponseWriter, r *http.Request) error {
	var req struct {
		IDs *[]int64 `json:"ids"`
	}
	if err := httpx.Decode(w, r, httpx.MaxBodyBytes, &req); err != nil {
		return err
	}
	if req.IDs == nil {
		return httpx.InvalidRequest("ids: required")
	}
	if len(*req.IDs) > maxLookupIDs {
		return httpx.InvalidRequest("ids: too many ids, max %d", maxLookupIDs)
	}
	ids := make([]int64, 0, len(*req.IDs))
	seen := make(map[int64]bool, len(*req.IDs))
	for _, id := range *req.IDs {
		if id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	users := make(map[int64]map[string]any)
	add := func(id int64, field string, v any) {
		if users[id] == nil {
			users[id] = make(map[string]any)
		}
		users[id][field] = v
	}
	if len(ids) > 0 {
		for _, m := range s.Modules {
			found, err := m.Lookup(r.Context(), ids)
			if err != nil {
				return err
			}
			for id, v := range found {
				add(id, m.Field(), v)
			}
		}
		clients, err := s.Clients.GetMany(r.Context(), ids)
		if err != nil {
			return err
		}
		for id, c := range clients {
			if c.Visible(s.Now(), s.ClientTTL) {
				add(id, "client", true)
			}
		}
	}
	return httpx.WriteJSON(w, http.StatusOK, map[string]any{"users": users})
}
