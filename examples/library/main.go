package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/brustolin/siesta"
)

type book struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	Available bool   `json:"available"`
}

type createBookRequest struct {
	Body struct {
		Title string `json:"title"`
	} `siesta:"body"`
}

func (r createBookRequest) Validate() error {
	if strings.TrimSpace(r.Body.Title) == "" {
		return siesta.BadRequest("Book title is required")
	}
	return nil
}

type bookRequest struct {
	ID int `siesta:"route:id"`
}

type library struct {
	mu    sync.Mutex
	books []book
}

func (l *library) add(_ context.Context, req createBookRequest) (book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	b := book{ID: len(l.books) + 1, Title: req.Body.Title, Available: true}
	l.books = append(l.books, b)
	return b, nil
}

func (l *library) list(_ context.Context, _ siesta.Empty) ([]book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]book{}, l.books...), nil
}

func (l *library) get(_ context.Context, req bookRequest) (book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if req.ID < 1 || req.ID > len(l.books) {
		return book{}, siesta.NotFound("Book not found")
	}
	return l.books[req.ID-1], nil
}

func (l *library) borrow(_ context.Context, req bookRequest) (book, error) {
	return l.setAvailability(req.ID, false)
}

func (l *library) returnBook(_ context.Context, req bookRequest) (book, error) {
	return l.setAvailability(req.ID, true)
}

func (l *library) setAvailability(id int, available bool) (book, error) {
	l.mu.Lock()
	defer l.mu.Unlock()

	if id < 1 || id > len(l.books) {
		return book{}, siesta.NotFound("Book not found")
	}
	b := &l.books[id-1]
	if b.Available == available {
		if available {
			return book{}, siesta.Conflict("Book is already available")
		}
		return book{}, siesta.Conflict("Book is already borrowed")
	}
	b.Available = available
	return *b, nil
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.Printf("%s %s", r.Method, r.URL.Path)
		next.ServeHTTP(w, r)
	})
}

func requireLibraryCard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Library-Card") != "demo-card" {
			http.Error(w, "A valid library card is required", http.StatusForbidden)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func limitBody(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		next.ServeHTTP(w, r)
	})
}

func main() {
	catalog := &library{}
	app := siesta.New()
	app.Use(logRequests)

	api := app.Group("/api")
	api.Get("/books", catalog.list)
	api.Post("/books", catalog.add, limitBody)
	api.Get("/books/{id}", catalog.get)

	lending := api.Group("/books/{id}")
	lending.Use(requireLibraryCard)
	lending.Post("/borrow", catalog.borrow)
	lending.Post("/return", catalog.returnBook)

	const addr = "127.0.0.1:8080"
	log.Printf("Library listening on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, app))
}
