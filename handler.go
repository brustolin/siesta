package siesta

import (
	"context"
	"encoding"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
)

// Empty is a convenience request type for endpoints without bound input.
type Empty = struct{}

var (
	contextType       = reflect.TypeOf((*context.Context)(nil)).Elem()
	errorType         = reflect.TypeOf((*error)(nil)).Elem()
	jsonMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

type compiledHandler struct {
	function       reflect.Value
	requestType    reflect.Type
	pointerRequest bool
	binding        bindingPlan
}

func compileHandler(route, path string, handler any) *compiledHandler {
	function := reflect.ValueOf(handler)
	invalid := func(reason string) {
		panic(fmt.Sprintf("siesta: route %q: invalid handler %T: %s", route, handler, reason))
	}
	if !function.IsValid() || function.Kind() != reflect.Func || function.IsNil() {
		invalid("expected a non-nil function")
	}
	kind := function.Type()
	if kind.IsVariadic() || kind.NumIn() != 2 || kind.NumOut() != 2 || kind.In(0) != contextType || kind.Out(1) != errorType {
		invalid("expected func(context.Context, TRequest) (TResponse, error)")
	}
	requestType := kind.In(1)
	pointerRequest := requestType.Kind() == reflect.Pointer
	if pointerRequest {
		requestType = requestType.Elem()
	}
	if requestType.Kind() != reflect.Struct {
		invalid("request must be a struct or pointer to a struct")
	}
	if !jsonResponsePossible(kind.Out(0)) {
		invalid("response type cannot be JSON encoded")
	}
	return &compiledHandler{function: function, requestType: requestType, pointerRequest: pointerRequest, binding: compileBinding(route, path, requestType)}
}

func jsonResponsePossible(t reflect.Type) bool {
	seen := make(map[reflect.Type]bool)
	for {
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			return true
		}
		switch t.Kind() {
		case reflect.Chan, reflect.Func, reflect.Complex64, reflect.Complex128, reflect.UnsafePointer:
			return false
		case reflect.Map:
			return jsonKeyKind(t.Key()) || t.Key().Implements(textMarshalerType)
		case reflect.Pointer:
			if seen[t] {
				return true // A recursive pointer can still have a nil JSON value.
			}
			seen[t] = true
			t = t.Elem()
		default:
			return true
		}
	}
}

func jsonKeyKind(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.String, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return true
	default:
		return false
	}
}

func (h *compiledHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	request := reflect.New(h.requestType)
	if failure := h.binding.bind(r, request.Elem()); failure != nil {
		writeProblem(w, *failure)
		return
	}
	if failure := validate(request); failure != nil {
		writeProblem(w, *failure)
		return
	}
	argument := request
	if !h.pointerRequest {
		argument = request.Elem()
	}
	results := h.function.Call([]reflect.Value{reflect.ValueOf(r.Context()), argument})
	if !results[1].IsNil() {
		writeProblem(w, handlerProblem(results[1].Interface().(error)))
		return
	}
	writeSuccess(w, results[0].Interface())
}
