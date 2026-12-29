// Package siesta provides typed REST endpoints for Go's standard net/http
// package. Endpoints are ordinary functions or bound methods taking a context
// and a request struct and returning a JSON response and an error.
//
// Configure an App with routes, groups, and middleware before serving requests.
// Request fields are bound using siesta tags and may implement Validator.
package siesta
