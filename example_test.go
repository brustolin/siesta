package siesta_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"

	"github.com/brustolin/siesta"
)

func ExampleNew() {
	app := siesta.New()
	app.Get("/hello/{name}", func(_ context.Context, req struct {
		Name string `siesta:"route:name"`
	}) (string, error) {
		return "Hello, " + req.Name, nil
	})

	response := httptest.NewRecorder()
	app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/hello/Ada", nil))
	fmt.Println(response.Code, response.Body.String())
	// Output: 200 "Hello, Ada"
}

type userRequest struct {
	ID int `siesta:"route:id"`
}

type user struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type userHandler struct{}

func (userHandler) Get(_ context.Context, req userRequest) (user, error) {
	if req.ID != 1 {
		return user{}, siesta.NotFound("User not found")
	}
	return user{ID: req.ID, Name: "Ada"}, nil
}

func ExampleRouter() {
	app := siesta.New()
	api := app.Group("/api")
	api.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-API-Version", "1")
			next.ServeHTTP(w, r)
		})
	})
	users := api.Group("/users")
	handler := userHandler{}
	users.Get("/{id}", handler.Get)

	response := httptest.NewRecorder()
	app.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/users/1", nil))
	fmt.Println(response.Header().Get("X-API-Version"))
	fmt.Println(response.Body.String())
	// Output:
	// 1
	// {"id":1,"name":"Ada"}
}
