package sitesettings

import (
	"context"
	"net/http"

	"github.com/go-chi/chi/v5"

	"younithm/internal/auth"
)

// The clock format times are shown in, for the admin and visitors alike.
// "auto" follows the viewer's locale.
const clockKey = "display.clock"

var clocks = map[string]bool{"auto": true, "12": true, "24": true}

// Clock returns "auto", "12" or "24".
func (s *Store) Clock(ctx context.Context) (string, error) {
	v, _, err := s.get(ctx, clockKey)
	if !clocks[v] {
		v = "auto"
	}
	return v, err
}

// MountClock registers:
//
//	PUT /api/v1/admin/settings/clock  session  {"clock": "auto" | "12" | "24"}
//
// The value is read from GET /api/v1/site.
func MountClock(r chi.Router, s *Store) {
	r.Group(func(r chi.Router) {
		r.Use(auth.RequireSession)
		r.Put("/api/v1/admin/settings/clock", func(w http.ResponseWriter, req *http.Request) {
			var in struct {
				Clock string `json:"clock"`
			}
			if !decode(w, req, &in) {
				return
			}
			if !clocks[in.Clock] {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_input", "message": "clock must be auto, 12 or 24"})
				return
			}
			if err := s.put(req.Context(), clockKey, in.Clock); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "internal"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"clock": in.Clock})
		})
	})
}
