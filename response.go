package siesta

import (
	"encoding/json"
	"net/http"
)

// Response allows a handler to customize its HTTP response when it returns no error.
type Response[T any] struct {
	// Status is the HTTP status from 200 through 599. Zero defaults to 200.
	Status int
	// Headers replace matching response headers and preserve their multiple values.
	Headers http.Header
	// Body is serialized as JSON, except for nil values and statuses that prohibit content.
	Body T
}

// Created creates a 201 response with a JSON body.
func Created[T any](body T) Response[T] {
	return Response[T]{Status: http.StatusCreated, Body: body}
}

// Accepted creates a 202 response with a JSON body.
func Accepted[T any](body T) Response[T] {
	return Response[T]{Status: http.StatusAccepted, Body: body}
}

// NoContent creates a 204 response without a body.
func NoContent() Response[Empty] {
	return Response[Empty]{Status: http.StatusNoContent}
}

type responseValue interface {
	responseParts() (int, http.Header, any)
}

func (r Response[T]) responseParts() (int, http.Header, any) {
	return r.Status, r.Headers, r.Body
}

func writeProblem(w http.ResponseWriter, details ProblemDetails) {
	// ProblemDetails contains only JSON-compatible values.
	data, _ := json.Marshal(details)
	writeJSON(w, details.Status, "application/problem+json", data)
}

func writeSuccess(w http.ResponseWriter, value any) {
	status := http.StatusOK
	var headers http.Header
	response, wrapped := value.(responseValue)
	wrapped = wrapped && !isTypedNil(value)
	if wrapped {
		status, headers, value = response.responseParts()
		if status == 0 {
			status = http.StatusOK
		}
		if status < 200 || status > 599 {
			writeProblem(w, problem(http.StatusInternalServerError, "", nil))
			return
		}
	}

	emptyBody := value == nil || isTypedNil(value)
	if emptyBody && !wrapped {
		status = http.StatusNoContent
	}
	if emptyBody || status == http.StatusNoContent || status == http.StatusResetContent || status == http.StatusNotModified {
		applyResponseHeaders(w.Header(), headers)
		w.WriteHeader(status)
		return
	}

	data, err := json.Marshal(value)
	if err != nil {
		writeProblem(w, problem(http.StatusInternalServerError, "", nil))
		return
	}
	mediaType := "application/json"
	if wrapped {
		applyResponseHeaders(w.Header(), headers)
		if contentType := w.Header().Get("Content-Type"); contentType != "" {
			mediaType = contentType
		}
	}
	writeJSON(w, status, mediaType, data)
}

func applyResponseHeaders(destination, headers http.Header) {
	for key, values := range headers {
		destination[http.CanonicalHeaderKey(key)] = append([]string(nil), values...)
	}
}

func writeJSON(w http.ResponseWriter, status int, mediaType string, data []byte) {
	w.Header().Set("Content-Type", mediaType)
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
