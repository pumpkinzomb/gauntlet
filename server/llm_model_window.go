package server

import (
	"net/http"

	"github.com/Autumn-27/artex/agent"
)

// getModelWindow answers what the engine would use for ?model= on a profile
// that sets no context window, so the profile form shows the engine's own
// answer for a model that is not saved yet.
func (s *Server) getModelWindow(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, agent.ResolveWindow(r.URL.Query().Get("model"), 0))
}
