package siesta

import (
	"encoding/json"
	"net/http"
)

func writeProblem(w http.ResponseWriter, details ProblemDetails) {
	// ProblemDetails contains only JSON-compatible values.
	data, _ := json.Marshal(details)
	writeJSON(w, details.Status, "application/problem+json", data)
}

func writeSuccess(w http.ResponseWriter, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeProblem(w, problem(http.StatusInternalServerError, "", nil))
		return
	}
	writeJSON(w, http.StatusOK, "application/json", data)
}

func writeJSON(w http.ResponseWriter, status int, mediaType string, data []byte) {
	w.Header().Set("Content-Type", mediaType)
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
