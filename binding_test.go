package siesta_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brustolin/siesta"
)

type identifier string

func (i *identifier) UnmarshalText(data []byte) error {
	if !strings.HasPrefix(string(data), "id-") {
		return errors.New(string(data))
	}
	*i = identifier(strings.TrimPrefix(string(data), "id-"))
	return nil
}

type number int16

type payload struct {
	Title  string `json:"title"`
	Nested struct {
		Enabled bool `json:"enabled"`
	} `json:"nested"`
}

type combinedRequest struct {
	ID         number        `siesta:"route:id"`
	Name       string        `siesta:"query"`
	Optional   *bool         `siesta:"query:enabled"`
	Numbers    []uint8       `siesta:"query:n"`
	Extra      *[]identifier `siesta:"query:extra"`
	Date       time.Time     `siesta:"header:Date"`
	Identifier *identifier   `siesta:"cookie:session"`
	Body       payload       `siesta:"body"`
	Ignored    string
}

func TestCombinedBindings(t *testing.T) {
	app := siesta.New()
	var got combinedRequest
	app.Post("/items/{id}", func(_ context.Context, r combinedRequest) (string, error) { got = r; return "ok", nil })
	r := httptest.NewRequest("POST", "/items/-12?Name=Hello+World&Name=ignored&enabled=false&n=0&n=255&extra=id-a&extra=id-b", strings.NewReader(`{"title":"test","nested":{"enabled":true},"ignored":1}`))
	r.Header.Set("date", "2024-01-02T03:04:05Z")
	r.Header.Set("Content-Type", "application/json; charset=utf-8")
	r.Header.Set("Cookie", "session=id-user")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	checkJSON(t, w, `"ok"`)
	if got.ID != -12 || got.Name != "Hello World" || got.Optional == nil || *got.Optional || !reflect.DeepEqual(got.Numbers, []uint8{0, 255}) || got.Extra == nil || !reflect.DeepEqual(*got.Extra, []identifier{"a", "b"}) || got.Identifier == nil || *got.Identifier != "user" || got.Date.Year() != 2024 || got.Body.Title != "test" || !got.Body.Nested.Enabled || got.Ignored != "" {
		t.Fatalf("unexpected request %+v", got)
	}
}

func TestMissingAndMalformedBinding(t *testing.T) {
	app := siesta.New()
	called := false
	app.Post("/{id}", func(_ context.Context, r combinedRequest) (string, error) { called = true; return "unexpected", nil })
	r := httptest.NewRequest("POST", "/99999?Name=&enabled=maybe&n=256&n=-1&n=2&extra=private&broken=%zz", strings.NewReader(`{"title":3}`))
	r.Header.Set("Date", "secret-header")
	r.Header.Set("Cookie", "session=secret-cookie")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	problem := checkProblem(t, w, 400)
	for _, field := range []string{"ID", "Optional", "Numbers", "Extra", "Date", "Identifier", "Body"} {
		if len(problem.Errors[field]) == 0 {
			t.Errorf("missing field error %s in %+v", field, problem)
		}
	}
	if len(problem.Errors["Numbers"]) != 2 || len(problem.Errors["Name"]) != 0 || !strings.Contains(problem.Detail, "malformed query") || len(problem.Errors["$query"]) != 0 || called {
		t.Fatalf("unexpected problem %+v", problem)
	}
	for _, secret := range []string{"secret-header", "secret-cookie", "private", "%zz"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	w = request(t, app, "POST", "/1", "")
	problem = checkProblem(t, w, 400)
	for _, field := range []string{"Name", "Numbers", "Date", "Body"} {
		if len(problem.Errors[field]) == 0 {
			t.Errorf("missing required error %s", field)
		}
	}
	for _, field := range []string{"Optional", "Extra", "Identifier"} {
		if len(problem.Errors[field]) != 0 {
			t.Errorf("optional field %s failed", field)
		}
	}
}

func TestScalarBindings(t *testing.T) {
	type req struct {
		A int8     `siesta:"query:a"`
		B int32    `siesta:"query:b"`
		C int64    `siesta:"query:c"`
		D uint16   `siesta:"query:d"`
		E uint32   `siesta:"query:e"`
		F uint64   `siesta:"query:f"`
		G float32  `siesta:"query:g"`
		H float64  `siesta:"query:h"`
		I *string  `siesta:"header:X-Value"`
		J string   `siesta:"cookie:j"`
		K []string `siesta:"query:k"`
	}
	app := siesta.New()
	app.Get("/", func(_ context.Context, r req) (req, error) { return r, nil })
	r := httptest.NewRequest("GET", "/?a=-128&b=2147483647&c=-9223372036854775808&d=65535&e=4294967295&f=18446744073709551615&g=0.5&h=1e10&k=a,b&k=c", nil)
	r.Header.Set("x-value", "")
	r.Header.Set("Cookie", "j=")
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	var got req
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.A != -128 || got.B != 2147483647 || got.C != -9223372036854775808 || got.D != 65535 || got.E != 4294967295 || got.F != 18446744073709551615 || got.G != 0.5 || got.H != 1e10 || got.I == nil || *got.I != "" || got.J != "" || !reflect.DeepEqual(got.K, []string{"a,b", "c"}) {
		t.Fatal(got)
	}
}

func TestInvalidBindingDefinitions(t *testing.T) {
	cases := []any{
		func(context.Context, struct {
			field string `siesta:"query"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:""`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"unknown"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"query:"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"query:x:y"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"body:name"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"body"`
			Other string `siesta:"body"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field string `siesta:"route:missing"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field map[string]string `siesta:"query"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field []int `siesta:"header"`
		}) (string, error) {
			return "", nil
		},
		func(context.Context, struct {
			Field chan int `siesta:"body"`
		}) (string, error) {
			return "", nil
		},
	}
	for _, handler := range cases {
		t.Run(fmt.Sprintf("%T", handler), func(t *testing.T) { expectPanic(t, func() { siesta.New().Get("/{id}", handler) }) })
	}
}

type customJSON string

func (c *customJSON) UnmarshalJSON(data []byte) error {
	var value string
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*c = customJSON(strings.ToUpper(value))
	return nil
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("secret stream failure") }

type trackedReader struct{ read bool }

func (r *trackedReader) Read([]byte) (int, error) { r.read = true; return 0, io.EOF }

func TestBodyBinding(t *testing.T) {
	app := siesta.New()
	app.Post("/required", func(_ context.Context, r struct {
		Body payload `siesta:"body"`
	}) (payload, error) {
		return r.Body, nil
	})
	app.Post("/optional", func(_ context.Context, r struct {
		Body *customJSON `siesta:"body"`
	}) (*customJSON, error) {
		return r.Body, nil
	})
	app.Post("/ignored", emptyHandler)
	for _, tc := range []struct {
		path, body, media, want string
		code                    int
	}{
		{"/required", `{"title":"a","nested":{"enabled":false},"other":1}`, "", `{"title":"a","nested":{"enabled":false}}`, 200},
		{"/required", `{"title":"a","other":1}`, "", "", 400},
		{"/required", `{}`, "application/json; charset=utf-8", "", 400},
		{"/required", "", "", "", 400}, {"/required", " \t\n", "", "", 400}, {"/required", "null", "", "", 400},
		{"/required", "{", "", "", 400}, {"/required", `{"title":42}`, "", "", 400}, {"/required", `{} {}`, "", "", 400}, {"/required", `{} trailing`, "", "", 400},
		{"/required", `{}`, "text/plain", "", 400}, {"/required", `{}`, "application/json; broken", "", 400},
		{"/optional", "", "", "", 204}, {"/optional", "null", "", "", 204}, {"/optional", `"abc"`, "application/json", `"ABC"`, 200}, {"/optional", `42`, "", "", 400},
	} {
		t.Run(tc.path+tc.body+tc.media, func(t *testing.T) {
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body))
			if tc.media != "" {
				r.Header.Set("Content-Type", tc.media)
			}
			w := httptest.NewRecorder()
			app.ServeHTTP(w, r)
			if tc.code == 200 {
				checkJSON(t, w, tc.want)
			} else if tc.code == 204 {
				if w.Code != tc.code || w.Body.Len() != 0 || w.Header().Get("Content-Type") != "" {
					t.Fatal(w.Code, w.Body.String(), w.Header())
				}
			} else {
				p := checkProblem(t, w, 400)
				if len(p.Errors["Body"]) == 0 {
					t.Fatal(p)
				}
			}
		})
	}
	r := httptest.NewRequest("POST", "/required", brokenReader{})
	w := httptest.NewRecorder()
	app.ServeHTTP(w, r)
	checkProblem(t, w, 400)
	if strings.Contains(w.Body.String(), "secret") {
		t.Fatal(w.Body)
	}
	reader := &trackedReader{}
	r = httptest.NewRequest("POST", "/ignored", reader)
	w = httptest.NewRecorder()
	app.ServeHTTP(w, r)
	checkJSON(t, w, `"ok"`)
	if reader.read {
		t.Fatal("unrelated body consumed")
	}
}

type RequiredEmbedded struct {
	Promoted string `json:"promoted"`
}

type RequiredAmbiguousA struct {
	Conflict string
}

type RequiredAmbiguousB struct {
	Conflict string
}

type requiredNode struct {
	Name string        `json:"name"`
	Next *requiredNode `json:"next"`
}

func TestRequiredBodyProperties(t *testing.T) {
	type body struct {
		RequiredEmbedded
		RequiredAmbiguousA
		RequiredAmbiguousB
		Count   int                     `json:"count,omitempty"`
		Enabled bool                    `json:"enabled"`
		Name    string                  `json:"name"`
		Items   []requiredNode          `json:"items"`
		Fixed   [1]requiredNode         `json:"fixed"`
		Lookup  map[string]requiredNode `json:"lookup"`
		Any     any                     `json:"any"`
		Raw     json.RawMessage         `json:"raw"`
		Date    time.Time               `json:"date"`
		ID      identifier              `json:"id"`
		Option  *string                 `json:"option"`
		Nested  *requiredNode           `json:"nested"`
		Ignored string                  `json:"-"`
		private string
	}
	app := siesta.New()
	called := false
	app.Post("/", func(_ context.Context, r struct {
		Body *body `siesta:"body"`
	}) (string, error) {
		called = true
		return "ok", nil
	})
	valid := `{"promoted":"","count":0,"enabled":false,"name":"","items":[],"fixed":[{"name":""}],"lookup":{},"any":false,"raw":{},"date":"2024-01-02T03:04:05Z","id":"id-test"}`
	cases := []struct {
		name, body string
		failures   []string
	}{
		{"zero values", valid, nil},
		{"omitted optional body", "", nil},
		{"null optional body", `null`, nil},
		{"null optional properties", strings.TrimSuffix(valid, "}") + `,"option":null,"nested":null}`, nil},
		{"case insensitive and ignored", strings.Replace(valid, `"promoted"`, `"PROMOTED"`, 1), nil},
		{"missing", strings.Replace(valid, `"count":0,`, "", 1), []string{"count is required"}},
		{"null values", strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(valid, `"enabled":false`, `"enabled":null`), `"items":[]`, `"items":null`), `"raw":{}`, `"raw":null`), []string{"enabled must not be null", "items must not be null", "raw must not be null"}},
		{"nested pointer", strings.TrimSuffix(valid, "}") + `,"nested":{}}`, []string{"nested.name is required"}},
		{"recursive", strings.TrimSuffix(valid, "}") + `,"nested":{"name":"x","next":{"name":null}}}`, []string{"nested.next.name must not be null"}},
		{"slice objects", strings.Replace(valid, `"items":[]`, `"items":[{}, {"name":null}, {"name":"ok"}]`, 1), []string{"items[0].name is required", "items[1].name must not be null"}},
		{"fixed array", strings.Replace(valid, `"fixed":[{"name":""}]`, `"fixed":[{}]`, 1), []string{"fixed[0].name is required"}},
		{"map values", strings.Replace(valid, `"lookup":{}`, `"lookup":{"b":{},"a":{"name":null}}`, 1), []string{`lookup["a"].name must not be null`, `lookup["b"].name is required`}},
		{"custom decoder required", strings.Replace(valid, `"date":"2024-01-02T03:04:05Z"`, `"date":null`, 1), []string{"date must not be null"}},
		{"duplicate keys", strings.TrimSuffix(valid, "}") + `,"COUNT":null}`, []string{"count must not be null"}},
		{"merged nested object", strings.TrimSuffix(valid, "}") + `,"nested":{"name":"ok"},"nested":{"next":null}}`, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called = false
			w := request(t, app, "POST", "/", tc.body)
			if len(tc.failures) == 0 {
				if w.Code != 200 || !called {
					t.Fatalf("expected successful binding, got %d %s", w.Code, w.Body)
				}
				return
			}
			problem := checkProblem(t, w, 400)
			if called || len(problem.Errors) != 1 || !reflect.DeepEqual(problem.Errors["Body"], tc.failures) {
				t.Fatalf("unexpected validation result %+v (handler called: %t), want %v", problem, called, tc.failures)
			}
		})
	}
}

type requiredBodyValidationRequest struct {
	Body struct {
		Name string `json:"name"`
	} `siesta:"body"`
	Validated bool
}

func (r *requiredBodyValidationRequest) Validate() error {
	if r.Body.Name == "" {
		return errors.New("semantic validation ran")
	}
	r.Validated = true
	return nil
}

func TestRequiredBodyBeforeSemanticValidation(t *testing.T) {
	app := siesta.New()
	app.Post("/", func(_ context.Context, r requiredBodyValidationRequest) (bool, error) {
		return r.Validated, nil
	})
	p := checkProblem(t, request(t, app, "POST", "/", `{}`), 400)
	if p.Detail != "Request binding failed" || !reflect.DeepEqual(p.Errors["Body"], []string{"name is required"}) {
		t.Fatal(p)
	}
	p = checkProblem(t, request(t, app, "POST", "/", `{"name":""}`), 400)
	if p.Detail != "semantic validation ran" {
		t.Fatal(p)
	}
	checkJSON(t, request(t, app, "POST", "/", `{"name":"valid"}`), `true`)
}

func TestRequiredBodyCollectionElements(t *testing.T) {
	app := siesta.New()
	app.Post("/", func(_ context.Context, r struct {
		Body []*requiredNode `siesta:"body"`
	}) (string, error) {
		return "ok", nil
	})
	checkJSON(t, request(t, app, "POST", "/", `[null,{"name":""}]`), `"ok"`)
	p := checkProblem(t, request(t, app, "POST", "/", `[null,{}]`), 400)
	if !reflect.DeepEqual(p.Errors["Body"], []string{"[1].name is required"}) {
		t.Fatal(p)
	}
}
