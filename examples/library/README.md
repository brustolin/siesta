# Library lending API

A small Siesta application where books can be added to a catalog, borrowed, and returned. All requests share an in-memory catalog, so borrowing a book changes what subsequent requests see. Restarting the server resets the catalog.

From the repository root, run:

```sh
go run ./examples/library
```

Run the requests in [`requests.http`](requests.http) from top to bottom against a fresh server, or follow the same lending story using curl:

```sh
curl -X POST http://127.0.0.1:8080/api/books \
  -H 'Content-Type: application/json' \
  -d '{"title":"The Go Programming Language"}'
curl http://127.0.0.1:8080/api/books
curl http://127.0.0.1:8080/api/books/1

# A library card is required to borrow or return a book.
curl -i -X POST http://127.0.0.1:8080/api/books/1/borrow
curl -X POST http://127.0.0.1:8080/api/books/1/borrow \
  -H 'X-Library-Card: demo-card'
curl http://127.0.0.1:8080/api/books

# Borrowing the same book twice returns HTTP 409.
curl -i -X POST http://127.0.0.1:8080/api/books/1/borrow \
  -H 'X-Library-Card: demo-card'
curl -X POST http://127.0.0.1:8080/api/books/1/return \
  -H 'X-Library-Card: demo-card'
curl http://127.0.0.1:8080/api/books/1
```

The application logs every request. The nested lending group checks the demo library card, and the book creation endpoint limits request bodies to 1 KiB. All three middleware functions use the standard `net/http` middleware signature.
