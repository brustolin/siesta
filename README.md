# Siesta

Siesta is a lightweight typed REST framework for Go. Define endpoints with ordinary Go functions and bound methods. Siesta binds HTTP request data to structs, validates input, and serializes responses using the standard library.

## Installation

Requires Go 1.22 or newer. Siesta has no external dependencies.

```sh
go get github.com/brustolin/siesta
```

## Quick start

```go
package main

import (
    "context"
    "log"
    "net/http"

    "github.com/brustolin/siesta"
)

type GreetRequest struct {
    Name string `siesta:"route:name"`
    Formal *bool `siesta:"query:formal"`
}

func greet(ctx context.Context, req GreetRequest) (string, error) {
    if req.Formal != nil && *req.Formal {
        return "Good day, " + req.Name, nil
    }
    return "Hello, " + req.Name, nil
}

func main() {
    app := siesta.New()
    app.Get("/hello/{name}", greet)
    log.Fatal(http.ListenAndServe(":8080", app))
}
```

`GET /hello/Ada?formal=true` responds with HTTP 200 and the JSON string `"Good day, Ada"`.

## Endpoints and routing

An endpoint uses the signature below, where `TRequest` is a struct or pointer to a struct and `TResponse` is a JSON-compatible value.

```go
func(context.Context, TRequest) (TResponse, error)
```

Use `siesta.Empty` for an endpoint without input. Siesta provides `Get`, `Post`, `Put`, `Patch`, and `Delete`, plus `Map` for any valid HTTP method. It uses the standard `http.ServeMux` pattern syntax, including named wildcards, subtree paths, `{$}` exact-end patterns, and implicit HEAD matching for GET.

An `App` is an `http.Handler` and may run directly in an `http.Server` or be mounted in another router with `http.StripPrefix` when needed.

### Groups, middleware, and methods

Handlers can be bound methods on objects with ordinary Go dependencies.

```go
type GetUserRequest struct {
    ID int `siesta:"route:id"`
}

type User struct {
    ID int `json:"id"`
    Name string `json:"name"`
}

type UserHandler struct{}

func (h *UserHandler) Get(ctx context.Context, req GetUserRequest) (User, error) {
    if req.ID != 1 {
        return User{}, siesta.NotFound("User not found")
    }
    return User{ID: req.ID, Name: "Ada"}, nil
}

func register(app *siesta.App) {
    api := app.Group("/api")
    api.Use(func(next http.Handler) http.Handler {
        return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
            w.Header().Set("X-API-Version", "1")
            next.ServeHTTP(w, r)
        })
    })
    users := api.Group("/users")
    handler := &UserHandler{}
    users.Get("/{id}", handler.Get)
}
```

Middleware uses `func(http.Handler) http.Handler`. On an incoming request, application middleware executes first, followed by route matching, group middleware from outermost to innermost, and endpoint middleware. Binding, validation, and handler execution follow. Register endpoint-specific middleware as additional arguments to a verb helper or `Map`. Middleware may short-circuit or pass an updated request to the next handler.

## Request binding

Use `siesta:"source:name"` on exported top-level request fields. Omitting the name uses the field name exactly. `body` takes no name.

| Source | Example | Input |
| --- | --- | --- |
| Route | `siesta:"route:id"` | Named route wildcard |
| Query | `siesta:"query:page"` | Query parameter |
| Header | `siesta:"header:Authorization"` | HTTP header |
| Cookie | `siesta:"cookie:session"` | HTTP cookie |
| Body | `siesta:"body"` | JSON body |

Non-pointer fields are required. Pointer fields are optional and remain nil when absent. Explicit empty strings are accepted for string fields. Text fields support strings, booleans, signed and unsigned integers, floating-point types, named scalar types, and `encoding.TextUnmarshaler` implementations. Query slices bind repeated values in order, while scalar fields use the first value.

A body field accepts any supported JSON destination and uses standard `json` tags. Siesta accepts `application/json` and its media type parameters, or a missing Content-Type. Unknown properties are ignored. Required bodies reject empty input and JSON null. Optional pointer bodies accept both. Within JSON objects, non-pointer struct properties must be present and non-null, while pointer properties may be omitted or null. Explicit zero values and empty collections are accepted. These rules apply recursively to nested objects, including objects in slices, arrays, and maps. JSON tags determine property names and exclusions; `omitempty` does not make a property optional for input. Values with custom JSON or text unmarshaling retain their decoder behavior. Missing or null required properties produce HTTP 400 errors grouped under the body field, with JSON property paths in the messages. Body read and query parsing failures produce HTTP 400, and available field errors are collected together. Use standard middleware such as `http.MaxBytesReader` to impose request size limits.

## Validation

Implement `Validate() error` on a request struct or its pointer. Siesta runs validation once after successful binding, including pointer-receiver validators on value requests.

```go
type CreateUserRequest struct {
    Name string `siesta:"query:name"`
}

func (r *CreateUserRequest) Validate() error {
    if r.Name == "" {
        return siesta.Error{
            Status: http.StatusBadRequest,
            Message: "Invalid request",
            Errors: map[string][]string{"Name": {"Name is required"}},
        }
    }
    return nil
}
```

Validation errors always return HTTP 400 and preserve typed field errors.

## Responses and errors

By default, successful handlers return HTTP 200 with `application/json`, even for POST or DELETE. Nil responses, including typed nil pointers, slices, and maps, return HTTP 204 with an empty body. Non-nil empty collections and other non-nil values are serialized normally. Siesta serializes the response before writing successful headers.

Use `siesta.Response[T]` to customize the HTTP status and headers while returning a typed JSON body.

```go
func CreateUser(ctx context.Context, req CreateUserRequest) (siesta.Response[User], error) {
    user := User{Name: req.Name}
    return siesta.Response[User]{
        Status:  http.StatusCreated,
        Headers: http.Header{"Location": {"/users/1"}},
        Body:    user,
    }, nil
}
```

`Status` accepts codes from 200 through 599 and defaults to 200 when zero. Invalid codes produce a generic HTTP 500. Returned headers replace matching middleware headers, preserving multiple values. JSON responses default to `application/json` unless a Content-Type is supplied.

Convenience functions include `siesta.Created(body)` for 201, `siesta.Accepted(body)` for 202, and `siesta.NoContent()` for 204. A nil `Body` in a non-nil `Response[T]` produces an empty body while preserving the wrapper's status and headers. Responses with an empty body or status 204, 205, or 304 do not receive a default Content-Type. A non-nil handler error takes precedence over any returned response.

Return `siesta.Error` or `*siesta.Error` to specify an HTTP status in the range 400–599, an optional client-facing message, and optional field errors. Constructors include `BadRequest`, `Unauthorized`, `Forbidden`, `NotFound`, and `Conflict`. Wrapped typed errors are supported. Unexpected errors and serialization failures return a generic HTTP 500 response.

Framework errors use `application/problem+json` with `about:blank`, a status title, a matching status code, a detail, and optional errors grouped by Go field name. For example:

```json
{
  "type": "about:blank",
  "title": "Bad Request",
  "status": 400,
  "detail": "Request binding failed",
  "errors": {"ID": ["Value is required"]}
}
```

Native routing misses and method mismatches use the same format. Method mismatches preserve `Allow`; native routing redirects and responses written by middleware retain their usual HTTP behavior. On a native HEAD request the HTTP server suppresses the body.

## Configuration lifecycle

Create and configure the application before serving requests. Invalid endpoints, binding tags, route patterns, and conflicting routes panic during registration. The first request freezes the configuration and builds all middleware chains, including middleware added after endpoint registration. Further calls to mutate the application or any existing group panic. Concurrent requests use independent request values, and the application can be shared across requests safely. Handler and middleware state is the application's responsibility.

## Development

```sh
gofmt -l .
go vet ./...
go test ./...
go test -race ./...
go test -cover ./...
go doc -all .
go list -m all
```
