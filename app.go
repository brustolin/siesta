package siesta

import (
	"net/http"
	"sync"
)

// App is the root router and an http.Handler. Its configuration becomes
// immutable when it serves its first request. Create an App with New.
type App struct {
	*routeGroup
	mu        sync.Mutex
	frozen    bool
	once      sync.Once
	mux       *http.ServeMux
	endpoints []*endpointRoute
	handler   http.Handler
}

// New creates an empty application ready to register endpoints and middleware.
func New() *App {
	app := &App{mux: http.NewServeMux()}
	app.routeGroup = &routeGroup{app: app}
	return app
}

// ServeHTTP dispatches a request using the application's routes and middleware.
// The first call finalizes configuration, including all middleware chains.
func (a *App) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.once.Do(a.freeze)
	a.handler.ServeHTTP(w, r)
}

func (a *App) freeze() {
	a.mu.Lock()
	a.frozen = true
	a.mu.Unlock()

	for _, endpoint := range a.endpoints {
		var chain []Middleware
		for group := endpoint.group; group.parent != nil; group = group.parent {
			chain = append(append([]Middleware(nil), group.middlewares...), chain...)
		}
		chain = append(chain, endpoint.middlewares...)
		endpoint.handler = wrapMiddleware(endpoint.handler, chain)
	}
	a.handler = wrapMiddleware(http.HandlerFunc(a.dispatch), a.middlewares)
}

func (a *App) dispatch(w http.ResponseWriter, r *http.Request) {
	native, pattern := a.mux.Handler(r)
	if pattern != "" {
		a.mux.ServeHTTP(w, r)
		return
	}
	// Native mux outcomes without a matched pattern can be routing errors or
	// canonicalization redirects. Only convert the former to Problem Details.
	capture := &routingResponse{header: w.Header().Clone()}
	native.ServeHTTP(capture, r)
	for key := range w.Header() {
		delete(w.Header(), key)
	}
	for key, values := range capture.header {
		w.Header()[key] = values
	}
	if capture.status == http.StatusNotFound || capture.status == http.StatusMethodNotAllowed {
		writeProblem(w, problem(capture.status, "", nil))
		return
	}
	w.WriteHeader(capture.status)
	_, _ = w.Write(capture.body)
}

// routingResponse captures only the mux's own unmatched responses.
type routingResponse struct {
	header http.Header
	status int
	body   []byte
}

func (r *routingResponse) Header() http.Header    { return r.header }
func (r *routingResponse) WriteHeader(status int) { r.status = status }
func (r *routingResponse) Write(data []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	r.body = append(r.body, data...)
	return len(data), nil
}
