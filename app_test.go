package siesta_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brustolin/siesta"
)

func request(t *testing.T, app http.Handler, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest(method, target, strings.NewReader(body)))
	return w
}

func checkProblem(t *testing.T, w *httptest.ResponseRecorder, status int) siesta.ProblemDetails {
	t.Helper()
	if w.Code != status || w.Header().Get("Content-Type") != "application/problem+json" {
		t.Fatalf("expected problem %d, got %d %v %s", status, w.Code, w.Header(), w.Body)
	}
	var problem siesta.ProblemDetails
	if err := json.Unmarshal(w.Body.Bytes(), &problem); err != nil {
		t.Fatal(err)
	}
	if problem.Type != "about:blank" || problem.Status != status || problem.Title == "" || problem.Detail == "" {
		t.Fatalf("invalid problem: %+v", problem)
	}
	return problem
}

func checkJSON(t *testing.T, w *httptest.ResponseRecorder, expected string) {
	t.Helper()
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" || w.Body.String() != expected {
		t.Fatalf("expected %s, got %d %v %s", expected, w.Code, w.Header(), w.Body)
	}
}

func expectPanic(t *testing.T, f func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Error("expected a configuration panic")
		}
	}()
	f()
}

func emptyHandler(context.Context, siesta.Empty) (string, error) { return "ok", nil }

type routeRequest struct {
	ID string `siesta:"route:id"`
}

type methodHandler struct{ prefix string }

func (h *methodHandler) Get(_ context.Context, req *routeRequest) (string, error) {
	return h.prefix + req.ID, nil
}

func TestRouting(t *testing.T) {
	app := siesta.New()
	api := app.Group("/api/").Group("/users")
	h := &methodHandler{prefix: "user:"}
	api.Get("/{id}", h.Get)
	api.Get("/special", func(context.Context, siesta.Empty) (string, error) { return "specific", nil })
	app.Group("/api/users").Post("/{$}", emptyHandler)
	api.Put("/{id}", emptyHandler)
	api.Patch("/{id}", emptyHandler)
	api.Delete("/{id}", emptyHandler)
	api.Map("OPTIONS", "/{id}", emptyHandler)
	app.Get("/files/{path...}", func(_ context.Context, r struct {
		Path string `siesta:"route:path"`
	}) (string, error) {
		return r.Path, nil
	})
	app.Get("/tree/", emptyHandler)
	app.Get("/with space", emptyHandler)
	app.Get("/exact/{$}", emptyHandler)
	app.Get("/handler-404", func(context.Context, siesta.Empty) (string, error) { return "", siesta.NotFound("missing item") })
	for _, tc := range []struct{ method, path, want string }{
		{"GET", "/api/users/a%20b", `"user:a b"`}, {"GET", "/api/users/special", `"specific"`}, {"POST", "/api/users/", `"ok"`},
		{"PUT", "/api/users/42", `"ok"`}, {"PATCH", "/api/users/42", `"ok"`}, {"DELETE", "/api/users/42", `"ok"`}, {"OPTIONS", "/api/users/42", `"ok"`},
		{"GET", "/files/a/b", `"a/b"`}, {"GET", "/files/", `""`}, {"GET", "/tree/sub/path", `"ok"`}, {"GET", "/with%20space", `"ok"`}, {"GET", "/exact/", `"ok"`},
	} {
		t.Run(tc.method+tc.path, func(t *testing.T) { checkJSON(t, request(t, app, tc.method, tc.path, ""), tc.want) })
	}
	w := request(t, app, "POST", "/api/users/42", "")
	checkProblem(t, w, 405)
	for _, method := range []string{"GET", "HEAD", "PUT", "PATCH", "DELETE", "OPTIONS"} {
		if !strings.Contains(w.Header().Get("Allow"), method) {
			t.Errorf("Allow: %s", w.Header().Get("Allow"))
		}
	}
	checkProblem(t, request(t, app, "GET", "/missing", ""), 404)
	checkProblem(t, request(t, app, "GET", "/exact/sub", ""), 404)
	if p := checkProblem(t, request(t, app, "GET", "/handler-404", ""), 404); p.Detail != "missing item" {
		t.Fatal(p)
	}
	// Compare redirects against the native mux to preserve version-specific semantics.
	native := http.NewServeMux()
	native.HandleFunc("GET /tree/", func(http.ResponseWriter, *http.Request) {})
	for _, path := range []string{"/tree", "//missing", "/tree/../missing"} {
		got := request(t, app, "GET", path, "")
		want := request(t, native, "GET", path, "")
		if got.Code != want.Code || got.Header().Get("Location") != want.Header().Get("Location") {
			t.Fatalf("redirect %s got %d %v; want %d %v", path, got.Code, got.Header(), want.Code, want.Header())
		}
	}
	outer := http.NewServeMux()
	outer.Handle("/mounted/", http.StripPrefix("/mounted", app))
	outer.HandleFunc("/other", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "other") })
	checkJSON(t, request(t, outer, "GET", "/mounted/api/users/42", ""), `"user:42"`)
	if w := request(t, outer, "GET", "/other", ""); w.Body.String() != "other" {
		t.Fatal(w.Body)
	}
	server := httptest.NewServer(app)
	defer server.Close()
	response, err := server.Client().Head(server.URL + "/api/users/42")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || response.StatusCode != 200 || len(data) != 0 || response.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("HEAD: %v %q %v", response, data, err)
	}
}

func TestMiddlewareAndContext(t *testing.T) {
	app := siesta.New()
	var order []string
	type key struct{}
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	middleware := func(label string) siesta.Middleware {
		return func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				order = append(order, label+" in")
				if label == "app" {
					r = r.WithContext(context.WithValue(r.Context(), key{}, "injected"))
				}
				next.ServeHTTP(w, r)
				order = append(order, label+" out")
			})
		}
	}
	parent := app.Group("/parent")
	child := parent.Group("/child")
	child.Get("/hit", func(received context.Context, _ siesta.Empty) (string, error) {
		order = append(order, "handler")
		if received.Value(key{}) != "injected" || received.Done() != ctx.Done() {
			t.Error("context did not survive middleware")
		}
		if deadline, ok := received.Deadline(); !ok || deadline.IsZero() {
			t.Error("deadline missing")
		}
		return "ok", nil
	}, middleware("endpoint"))
	child.Use(middleware("child"))
	parent.Use(middleware("parent"))
	app.Use(middleware("app"), middleware("second"))
	child.Get("/short", emptyHandler, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "blocked", 418) })
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/parent/child/hit", nil).WithContext(ctx))
	checkJSON(t, w, `"ok"`)
	want := []string{"app in", "second in", "parent in", "child in", "endpoint in", "handler", "endpoint out", "child out", "parent out", "second out", "app out"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order %v", order)
	}
	order = nil
	checkProblem(t, request(t, app, "GET", "/missing", ""), 404)
	if !reflect.DeepEqual(order, []string{"app in", "second in", "second out", "app out"}) {
		t.Fatal(order)
	}
	if w := request(t, app, "GET", "/parent/child/short", ""); w.Code != 418 || w.Body.String() != "blocked\n" {
		t.Fatal(w)
	}
	for _, mutate := range []func(){func() { app.Use(middleware("late")) }, func() { app.Group("/late") }, func() { child.Use(middleware("late")) }, func() { child.Group("/late") }, func() { child.Get("/late", emptyHandler) }} {
		expectPanic(t, mutate)
	}
}

func TestRegistrationFailures(t *testing.T) {
	var nilHandler func(context.Context, siesta.Empty) (string, error)
	cases := []any{nil, nilHandler, 1, func() {}, func(context.Context, ...siesta.Empty) (string, error) { return "", nil }, func(*http.Request, siesta.Empty) (string, error) { return "", nil }, func(context.Context, int) (string, error) { return "", nil }, func(context.Context, **siesta.Empty) (string, error) { return "", nil }, func(context.Context, siesta.Empty) (string, *siesta.Error) { return "", nil }, func(context.Context, siesta.Empty) (chan int, error) { return nil, nil }}
	for _, handler := range cases {
		t.Run(fmt.Sprintf("%T", handler), func(t *testing.T) { expectPanic(t, func() { siesta.New().Get("/", handler) }) })
	}
	for _, register := range []func(*siesta.App){
		func(a *siesta.App) { a.Get("relative", emptyHandler) }, func(a *siesta.App) { a.Map("GET POST", "/", emptyHandler) }, func(a *siesta.App) { a.Map("", "/", emptyHandler) }, func(a *siesta.App) { a.Get("/{invalid...}/x", emptyHandler) },
		func(a *siesta.App) { a.Get("/x", emptyHandler); a.Get("/x", emptyHandler) }, func(a *siesta.App) { a.Get("/", emptyHandler, nil) }, func(a *siesta.App) { a.Group("bad") },
	} {
		expectPanic(t, func() { register(siesta.New()) })
	}
}

func TestConcurrentRequests(t *testing.T) {
	app := siesta.New()
	group := app.Group("/items")
	var initialized atomic.Int32
	group.Get("/{id}", func(_ context.Context, r *routeRequest) (string, error) { return r.ID, nil })
	group.Use(func(next http.Handler) http.Handler { initialized.Add(1); return next })
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id := fmt.Sprint(i)
			w := httptest.NewRecorder()
			app.ServeHTTP(w, httptest.NewRequest("GET", "/items/"+id, nil))
			if w.Code != 200 || w.Body.String() != fmt.Sprintf("%q", id) {
				t.Errorf("request %d: %d %s", i, w.Code, w.Body)
			}
		}(i)
	}
	wg.Wait()
	if initialized.Load() != 1 {
		t.Fatal(initialized.Load())
	}
}

func TestPanicPropagation(t *testing.T) {
	app := siesta.New()
	app.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if recover() != nil {
					w.WriteHeader(503)
				}
			}()
			next.ServeHTTP(w, r)
		})
	})
	app.Get("/", func(context.Context, siesta.Empty) (string, error) { panic("handler panic") })
	if w := request(t, app, "GET", "/", ""); w.Code != 503 {
		t.Fatal(w.Code)
	}
}

func TestContextCancellation(t *testing.T) {
	app := siesta.New()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	app.Get("/", func(received context.Context, _ siesta.Empty) (string, error) {
		if received != ctx || !errors.Is(received.Err(), context.Canceled) {
			t.Error("context identity or cancellation lost")
		}
		return "ok", nil
	})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	checkJSON(t, w, `"ok"`)
}

func TestHeadPrecedence(t *testing.T) {
	app := siesta.New()
	app.Get("/", emptyHandler)
	app.Map(http.MethodHead, "/", func(context.Context, siesta.Empty) (string, error) {
		return "", siesta.Forbidden("explicit HEAD handler")
	})
	checkJSON(t, request(t, app, "GET", "/", ""), `"ok"`)
	checkProblem(t, request(t, app, "HEAD", "/", ""), 403)
}

func TestInvalidJSONMapTypes(t *testing.T) {
	expectPanic(t, func() {
		siesta.New().Get("/", func(context.Context, siesta.Empty) (map[bool]int, error) { return nil, nil })
	})
	expectPanic(t, func() {
		siesta.New().Post("/", func(context.Context, struct {
			Body *map[bool]int `siesta:"body"`
		}) (string, error) {
			return "", nil
		})
	})
}
