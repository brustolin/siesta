package siesta

import (
	"fmt"
	"net/http"
	"strings"
)

// Router registers endpoints, middleware, and nested groups before an App serves
// its first request. Invalid configuration panics.
type Router interface {
	// Use adds middleware to this router and its descendants.
	Use(middlewares ...Middleware)
	// Group creates a nested router under a route prefix.
	Group(prefix string) Router
	// Map registers an endpoint for an HTTP method and path pattern.
	Map(method, pattern string, handler any, middlewares ...Middleware)
	// Get registers a GET endpoint.
	Get(pattern string, handler any, middlewares ...Middleware)
	// Post registers a POST endpoint.
	Post(pattern string, handler any, middlewares ...Middleware)
	// Put registers a PUT endpoint.
	Put(pattern string, handler any, middlewares ...Middleware)
	// Patch registers a PATCH endpoint.
	Patch(pattern string, handler any, middlewares ...Middleware)
	// Delete registers a DELETE endpoint.
	Delete(pattern string, handler any, middlewares ...Middleware)
}

var (
	_ Router       = (*App)(nil)
	_ Router       = (*routeGroup)(nil)
	_ http.Handler = (*App)(nil)
)

type routeGroup struct {
	app         *App
	parent      *routeGroup
	prefix      string
	middlewares []Middleware
}

type endpointRoute struct {
	group       *routeGroup
	middlewares []Middleware
	handler     http.Handler
}

func (e *endpointRoute) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.handler.ServeHTTP(w, r)
}

// Use adds middleware to this router and every descendant endpoint.
func (g *routeGroup) Use(middlewares ...Middleware) {
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	g.checkConfig()
	checkMiddleware(g.prefix, middlewares)
	g.middlewares = append(g.middlewares, middlewares...)
}

// Group creates a nested router whose routes share the given path prefix.
func (g *routeGroup) Group(prefix string) Router {
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	g.checkConfig()
	checkPath(prefix)
	return &routeGroup{app: g.app, parent: g, prefix: joinPath(g.prefix, prefix)}
}

// Map registers a typed handler for an HTTP method and path pattern.
func (g *routeGroup) Map(method, pattern string, handler any, middlewares ...Middleware) {
	g.app.mu.Lock()
	defer g.app.mu.Unlock()
	g.checkConfig()
	checkPath(pattern)
	path := joinPath(g.prefix, pattern)
	route := method + " " + path
	if !validMethod(method) {
		panic(fmt.Sprintf("siesta: invalid method in route %q", route))
	}
	checkMiddleware(route, middlewares)
	execution := compileHandler(route, path, handler)
	endpoint := &endpointRoute{group: g, middlewares: append([]Middleware(nil), middlewares...), handler: execution}
	g.app.mux.Handle(route, endpoint)
	g.app.endpoints = append(g.app.endpoints, endpoint)
}

// Get registers a GET endpoint.
func (g *routeGroup) Get(pattern string, handler any, middlewares ...Middleware) {
	g.Map(http.MethodGet, pattern, handler, middlewares...)
}

// Post registers a POST endpoint.
func (g *routeGroup) Post(pattern string, handler any, middlewares ...Middleware) {
	g.Map(http.MethodPost, pattern, handler, middlewares...)
}

// Put registers a PUT endpoint.
func (g *routeGroup) Put(pattern string, handler any, middlewares ...Middleware) {
	g.Map(http.MethodPut, pattern, handler, middlewares...)
}

// Patch registers a PATCH endpoint.
func (g *routeGroup) Patch(pattern string, handler any, middlewares ...Middleware) {
	g.Map(http.MethodPatch, pattern, handler, middlewares...)
}

// Delete registers a DELETE endpoint.
func (g *routeGroup) Delete(pattern string, handler any, middlewares ...Middleware) {
	g.Map(http.MethodDelete, pattern, handler, middlewares...)
}

func (g *routeGroup) checkConfig() {
	if g.app.frozen {
		panic("siesta: configuration is frozen after the first request")
	}
}

func checkPath(path string) {
	if !strings.HasPrefix(path, "/") {
		panic(fmt.Sprintf("siesta: invalid path pattern %q", path))
	}
}

func joinPath(prefix, path string) string {
	if prefix == "" {
		return path
	}
	return strings.TrimSuffix(prefix, "/") + path
}

func validMethod(method string) bool {
	if method == "" {
		return false
	}
	for _, char := range method {
		if char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", char) {
			continue
		}
		return false
	}
	return true
}
