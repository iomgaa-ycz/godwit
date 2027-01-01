package admin

import "net/http"

func (h *Handler) readLiveStream(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	writeError(w, 500, "internal_error")
}

func (h *Handler) readMyLiveStream(w http.ResponseWriter, _ *http.Request, _ routeArgs) {
	writeError(w, 500, "internal_error")
}

func (h *Handler) StopStreams() {}
