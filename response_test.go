package siesta_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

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

type nilError struct{}

func (*nilError) Error() string { return "secret nil error" }

func TestResponses(t *testing.T) {
	var nilValue *int
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"struct", struct{ Value int }{3}, `{"Value":3}`}, {"string", "abc", `"abc"`}, {"slice", []string{"a", "b"}, `["a","b"]`}, {"array", [2]int{1, 2}, `[1,2]`}, {"map", map[string]int{"a": 1}, `{"a":1}`}, {"boolean", true, "true"}, {"number", 42, "42"}, {"nil", nil, "null"}, {"typed nil", nilValue, "null"}, {"custom", customResponse{}, `{"custom":true}`},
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
