package admin

import "net/http"

func (h *Handler) resetBreaker(w http.ResponseWriter, id string) string {
	reset, current, err := h.backend.ResetBreaker(id)
	if err != nil {
		return operationError(w, err)
	}
	writeJSON(w, 200, map[string]any{"account": id, "reset": reset, "breaker": breakerJSON(current)})
	if !reset {
		return "not_reset"
	}
	return "reset"
}
