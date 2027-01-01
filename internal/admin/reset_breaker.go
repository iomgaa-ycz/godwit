package admin

import "net/http"

func (h *Handler) resetBreaker(w http.ResponseWriter, id string) string {
	_, _, err := h.backend.ResetBreaker(id)
	h.log.Error("the breaker was not reset", "err", err)
	writeError(w, 500, "internal_error")
	return "internal_error"
}
