package siesta

import (
	"fmt"
	"net/http"
)

// Middleware wraps an HTTP handler using the standard net/http middleware pattern.
type Middleware = func(http.Handler) http.Handler

func checkMiddleware(route string, middlewares []Middleware) {
	for _, middleware := range middlewares {
		if middleware == nil {
			panic(fmt.Sprintf("siesta: nil middleware for %q", route))
		}
	}
}

func wrapMiddleware(handler http.Handler, middlewares []Middleware) http.Handler {
	for i := len(middlewares) - 1; i >= 0; i-- {
		handler = middlewares[i](handler)
	}
	return handler
}
