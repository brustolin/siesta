package siesta

import (
	"errors"
	"net/http"
	"reflect"
)

// Error represents an HTTP failure and optional field-level validation errors.
type Error struct {
	// Status is the HTTP failure status, from 400 through 599.
	Status int
	// Message is a client-facing explanation of the failure.
	Message string
	// Errors contains optional messages grouped by request field.
	Errors map[string][]string
}

// Error returns the client-facing message.
func (e Error) Error() string { return e.Message }

// BadRequest creates a 400 error.
func BadRequest(message string) Error { return Error{Status: http.StatusBadRequest, Message: message} }

// Unauthorized creates a 401 error.
func Unauthorized(message string) Error {
	return Error{Status: http.StatusUnauthorized, Message: message}
}

// Forbidden creates a 403 error.
func Forbidden(message string) Error { return Error{Status: http.StatusForbidden, Message: message} }

// NotFound creates a 404 error.
func NotFound(message string) Error { return Error{Status: http.StatusNotFound, Message: message} }

// Conflict creates a 409 error.
func Conflict(message string) Error { return Error{Status: http.StatusConflict, Message: message} }

// ProblemDetails is the JSON representation of an HTTP failure.
type ProblemDetails struct {
	// Type identifies the problem type. Siesta uses about:blank.
	Type string `json:"type"`
	// Title describes the HTTP status.
	Title string `json:"title"`
	// Status is the actual HTTP response status.
	Status int `json:"status"`
	// Detail provides a client-facing explanation.
	Detail string `json:"detail,omitempty"`
	// Errors contains optional field-level messages.
	Errors map[string][]string `json:"errors,omitempty"`
}

func problem(status int, message string, fields map[string][]string) ProblemDetails {
	title := http.StatusText(status)
	if title == "" {
		title = "HTTP Error"
	}
	if message == "" {
		message = title
	}
	return ProblemDetails{Type: "about:blank", Title: title, Status: status, Detail: message, Errors: fields}
}

func typedError(err error) (Error, bool) {
	var value Error
	if errors.As(err, &value) {
		return value, true
	}
	var pointer *Error
	if errors.As(err, &pointer) && pointer != nil {
		return *pointer, true
	}
	return Error{}, false
}

func isTypedNil(v any) bool {
	value := reflect.ValueOf(v)
	switch value.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice, reflect.UnsafePointer:
		return value.IsNil()
	default:
		return false
	}
}

func handlerProblem(err error) ProblemDetails {
	if !isTypedNil(err) {
		if value, ok := typedError(err); ok && value.Status >= 400 && value.Status <= 599 {
			return problem(value.Status, value.Message, value.Errors)
		}
	}
	return problem(http.StatusInternalServerError, "", nil)
}
