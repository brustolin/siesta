package siesta_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"unsafe"

	"github.com/brustolin/siesta"
)

type validationRequest struct {
	Count     int `siesta:"query:count"`
	Validated bool
}

func (v *validationRequest) Validate() error {
	if v.Count < 0 {
		return siesta.Error{Status: 409, Message: "invalid count", Errors: map[string][]string{"Count": {"must be positive", "try again"}}}
	}
	v.Validated = true
	return nil
}

type valueValidation struct {
	Fail bool `siesta:"query:fail"`
}

func (v valueValidation) Validate() error {
	if v.Fail {
		return errors.New("ordinary validation failure")
	}
	return nil
}

func TestValidation(t *testing.T) {
	app := siesta.New()
	called := 0
	app.Get("/value", func(_ context.Context, r validationRequest) (bool, error) { called++; return r.Validated, nil })
	app.Get("/pointer", func(_ context.Context, r *validationRequest) (bool, error) { called++; return r.Validated, nil })
	app.Get("/value-validation", func(_ context.Context, r *valueValidation) (bool, error) { called++; return !r.Fail, nil })
	for _, path := range []string{"/value", "/pointer"} {
		checkJSON(t, request(t, app, "GET", path+"?count=0", ""), "true")
		p := checkProblem(t, request(t, app, "GET", path+"?count=-1", ""), 400)
		if p.Detail != "invalid count" || !reflect.DeepEqual(p.Errors["Count"], []string{"must be positive", "try again"}) {
			t.Fatal(p)
		}
		p = checkProblem(t, request(t, app, "GET", path+"?count=bad", ""), 400)
		if p.Detail != "Request binding failed" {
			t.Fatal(p)
		}
	}
	checkJSON(t, request(t, app, "GET", "/value-validation?fail=false", ""), "true")
	p := checkProblem(t, request(t, app, "GET", "/value-validation?fail=true", ""), 400)
	if p.Detail != "ordinary validation failure" || called != 3 {
		t.Fatal(p, called)
	}
}

type customResponse struct{}

func (customResponse) MarshalJSON() ([]byte, error) { return []byte(`{"custom":true}`), nil }

type badResponse struct{}

func (badResponse) MarshalJSON() ([]byte, error) {
	return nil, errors.New("secret serialization failure")
}

type nullResponse struct{}

func (nullResponse) MarshalJSON() ([]byte, error) { return []byte("null"), nil }

type nilError struct{}

func (*nilError) Error() string { return "secret nil error" }

func TestResponses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"struct", struct{ Value int }{3}, `{"Value":3}`}, {"string", "abc", `"abc"`}, {"slice", []string{"a", "b"}, `["a","b"]`}, {"array", [2]int{1, 2}, `[1,2]`}, {"map", map[string]int{"a": 1}, `{"a":1}`}, {"boolean", true, "true"}, {"number", 42, "42"}, {"custom", customResponse{}, `{"custom":true}`},
		{"empty slice", []string{}, "[]"},
		{"empty map", map[string]int{}, "{}"},
		{"empty string", "", `""`},
		{"zero number", 0, "0"},
		{"false", false, "false"},
		{"custom null", nullResponse{}, "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := siesta.New()
			app.Get("/", func(context.Context, siesta.Empty) (any, error) { return tc.value, nil })
			checkJSON(t, request(t, app, "GET", "/", ""), tc.want)
		})
	}
	for _, value := range []any{badResponse{}, make(chan int), map[string]any{"invalid": func() {}}} {
		app := siesta.New()
		app.Get("/", func(context.Context, siesta.Empty) (any, error) { return value, nil })
		w := request(t, app, "GET", "/", "")
		p := checkProblem(t, w, 500)
		if p.Detail != "Internal Server Error" || strings.Contains(w.Body.String(), "secret") {
			t.Fatal(p)
		}
	}
}

func TestResponseOverrides(t *testing.T) {
	app := siesta.New()
	app.Post("/created", func(context.Context, siesta.Empty) (siesta.Response[customResponse], error) {
		return siesta.Created(customResponse{}), nil
	})
	app.Get("/headers", func(context.Context, siesta.Empty) (*siesta.Response[string], error) {
		return &siesta.Response[string]{
			Status: http.StatusFound,
			Headers: http.Header{
				"Location":     {"/created"},
				"Content-Type": {"application/custom+json"},
				"Set-Cookie":   {"a=1", "b=2"},
			},
			Body: "moved",
		}, nil
	}, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-Trace", "test")
			w.Header().Set("Set-Cookie", "old=1")
			next.ServeHTTP(w, r)
		})
	})
	w := request(t, app, "POST", "/created", "")
	if w.Code != http.StatusCreated || w.Body.String() != `{"custom":true}` || w.Header().Get("Content-Type") != "application/json" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
	w = request(t, app, "GET", "/headers", "")
	if w.Code != http.StatusFound || w.Body.String() != `"moved"` ||
		w.Header().Get("Location") != "/created" ||
		w.Header().Get("Content-Type") != "application/custom+json" ||
		w.Header().Get("X-Trace") != "test" ||
		!reflect.DeepEqual(w.Header().Values("Set-Cookie"), []string{"a=1", "b=2"}) {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
}

func TestResponseStatusAndBody(t *testing.T) {
	var nilResponse *siesta.Response[string]
	var nilValue *int
	for _, tc := range []struct {
		name   string
		value  any
		status int
		body   string
	}{
		{"default", siesta.Response[int]{Body: 42}, 200, "42"},
		{"accepted", siesta.Accepted([]int{1, 2}), 202, "[1,2]"},
		{"no content", siesta.NoContent(), 204, ""},
		{"reset content", siesta.Response[badResponse]{Status: 205}, 205, ""},
		{"not modified", siesta.Response[string]{Status: 304, Body: "ignored"}, 304, ""},
		{"client error", siesta.Response[string]{Status: 400, Body: "bad"}, 400, `"bad"`},
		{"server error", siesta.Response[string]{Status: 599, Body: "failed"}, 599, `"failed"`},
		{"nil", nil, 204, ""},
		{"nil pointer", nilValue, 204, ""},
		{"nil slice", []string(nil), 204, ""},
		{"nil map", map[string]int(nil), 204, ""},
		{"nil bytes", []byte(nil), 204, ""},
		{"nil channel", (chan int)(nil), 204, ""},
		{"nil function", (func())(nil), 204, ""},
		{"nil unsafe pointer", unsafe.Pointer(nil), 204, ""},
		{"nil response pointer", nilResponse, 204, ""},
		{"wrapped nil", siesta.Response[any]{}, 200, ""},
		{"wrapped nil pointer", siesta.Created(nilValue), 201, ""},
		{"wrapped nil slice", siesta.Accepted([]string(nil)), 202, ""},
		{"wrapped nil map", siesta.Response[map[string]int]{Status: 400}, 400, ""},
		{"wrapped custom null", siesta.Created(nullResponse{}), 201, "null"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := siesta.New()
			app.Get("/", func(context.Context, siesta.Empty) (any, error) { return tc.value, nil })
			w := request(t, app, "GET", "/", "")
			wantType := "application/json"
			if tc.body == "" {
				wantType = ""
			}
			if w.Code != tc.status || w.Body.String() != tc.body || w.Header().Get("Content-Type") != wantType {
				t.Fatal(w.Code, w.Body.String(), w.Header())
			}
		})
	}
}

func TestNilResponseHeaders(t *testing.T) {
	app := siesta.New()
	app.Post("/", func(context.Context, siesta.Empty) (siesta.Response[*int], error) {
		return siesta.Response[*int]{
			Status:  http.StatusCreated,
			Headers: http.Header{"Location": {"/created"}},
		}, nil
	})
	w := request(t, app, "POST", "/", "")
	if w.Code != http.StatusCreated || w.Body.Len() != 0 ||
		w.Header().Get("Location") != "/created" || w.Header().Get("Content-Type") != "" {
		t.Fatal(w.Code, w.Body.String(), w.Header())
	}
}

func TestResponseOverrideFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   any
		err    error
		want   int
	}{
		{"invalid negative status", -1, "body", nil, 500},
		{"informational status", 103, "body", nil, 500},
		{"invalid high status", 600, "body", nil, 500},
		{"invalid status with nil body", 600, nil, nil, 500},
		{"serialization failure", 201, badResponse{}, nil, 500},
		{"handler error", 201, badResponse{}, siesta.NotFound("gone"), 404},
		{"handler error with nil body", 201, nil, siesta.NotFound("gone"), 404},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := siesta.New()
			app.Get("/", func(context.Context, siesta.Empty) (siesta.Response[any], error) {
				return siesta.Response[any]{
					Status:  tc.status,
					Headers: http.Header{"Location": {"/created"}},
					Body:    tc.body,
				}, tc.err
			})
			w := request(t, app, "GET", "/", "")
			checkProblem(t, w, tc.want)
			if w.Header().Get("Location") != "" || strings.Contains(w.Body.String(), "secret") {
				t.Fatal(w.Header(), w.Body.String())
			}
		})
	}
}

func TestHandlerErrors(t *testing.T) {
	var nilPointer *siesta.Error
	var nilOther *nilError
	for _, tc := range []struct {
		err    error
		status int
		detail string
	}{
		{siesta.BadRequest("bad"), 400, "bad"}, {siesta.Unauthorized("auth"), 401, "auth"}, {siesta.Forbidden("denied"), 403, "denied"}, {siesta.NotFound("gone"), 404, "gone"}, {siesta.Conflict("conflict"), 409, "conflict"},
		{fmt.Errorf("wrapped: %w", siesta.NotFound("wrapped")), 404, "wrapped"}, {fmt.Errorf("wrapped: %w", &siesta.Error{Status: 422, Message: "pointer"}), 422, "pointer"}, {siesta.Error{Status: 499}, 499, "HTTP Error"}, {siesta.Error{Status: 400}, 400, "Bad Request"},
		{siesta.Error{Status: 200, Message: "secret"}, 500, "Internal Server Error"}, {siesta.Error{Status: 600}, 500, "Internal Server Error"}, {errors.New("secret"), 500, "Internal Server Error"}, {nilPointer, 500, "Internal Server Error"}, {nilOther, 500, "Internal Server Error"},
	} {
		t.Run(fmt.Sprintf("%d/%s", tc.status, tc.detail), func(t *testing.T) {
			app := siesta.New()
			app.Use(func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Header().Set("X-Trace", "test"); next.ServeHTTP(w, r) })
			})
			app.Get("/", func(context.Context, siesta.Empty) (any, error) { return make(chan int), tc.err })
			w := request(t, app, "GET", "/", "")
			p := checkProblem(t, w, tc.status)
			if p.Detail != tc.detail || w.Header().Get("X-Trace") != "test" || strings.Contains(w.Body.String(), "secret") {
				t.Fatal(p, w.Header())
			}
		})
	}
}
