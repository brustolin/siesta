package siesta

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"reflect"
	"strings"
)

type fieldBinder func(*http.Request, url.Values, reflect.Value) []string

type fieldBinding struct {
	index int
	name  string
	bind  fieldBinder
}

type bindingPlan []fieldBinding

var jsonUnmarshalerType = reflect.TypeOf((*json.Unmarshaler)(nil)).Elem()

func compileBinding(route, path string, requestType reflect.Type) bindingPlan {
	var plan bindingPlan
	bodySeen := false
	for index := 0; index < requestType.NumField(); index++ {
		field := requestType.Field(index)
		tag, exists := field.Tag.Lookup("siesta")
		if !exists {
			continue
		}
		invalid := func(reason string) {
			panic(fmt.Sprintf("siesta: route %q: field %s tag %q: %s", route, field.Name, tag, reason))
		}
		if !field.IsExported() {
			invalid("bound fields must be exported")
		}
		source, name, named := strings.Cut(tag, ":")
		if named && (name == "" || strings.Contains(name, ":")) {
			invalid("expected a nonempty source name")
		}
		if !named {
			name = field.Name
		}
		var bind fieldBinder
		switch source {
		case "body":
			if named {
				invalid("body tags cannot specify a name")
			}
			if bodySeen {
				invalid("only one body field is allowed")
			}
			if !jsonDestinationPossible(field.Type) {
				invalid("unsupported JSON destination type")
			}
			bodySeen = true
			schema := compileBodySchema(field.Type, make(map[reflect.Type]*bodySchema))
			bind = schema.bindBody
		case "route", "query", "header", "cookie":
			if source == "route" && !hasWildcard(path, name) {
				invalid("route wildcard does not exist")
			}
			bind = prepareField(source, name, field.Type)
			if bind == nil {
				invalid("unsupported text destination type")
			}
		default:
			invalid("unknown binding source")
		}
		plan = append(plan, fieldBinding{index: index, name: field.Name, bind: bind})
	}
	return plan
}

func hasWildcard(path, name string) bool {
	for _, segment := range strings.Split(path, "/") {
		if segment == "{"+name+"}" || segment == "{"+name+"...}" {
			return name != "$"
		}
	}
	return false
}

func jsonDestinationPossible(t reflect.Type) bool {
	seen := make(map[reflect.Type]bool)
	for {
		pointer := reflect.PointerTo(t)
		if t.Implements(jsonUnmarshalerType) || pointer.Implements(jsonUnmarshalerType) ||
			t.Implements(textUnmarshalerType) || pointer.Implements(textUnmarshalerType) {
			return true
		}
		switch t.Kind() {
		case reflect.Chan, reflect.Func, reflect.Complex64, reflect.Complex128, reflect.UnsafePointer:
			return false
		case reflect.Map:
			return jsonKeyKind(t.Key()) || reflect.PointerTo(t.Key()).Implements(textUnmarshalerType)
		case reflect.Pointer:
			if seen[t] {
				return false // No finite non-null destination exists.
			}
			seen[t] = true
			t = t.Elem()
		default:
			return true
		}
	}
}

func prepareField(source, name string, t reflect.Type) fieldBinder {
	optional := t.Kind() == reflect.Pointer
	if convert := prepareText(t); convert != nil {
		return func(r *http.Request, query url.Values, destination reflect.Value) []string {
			value, present := readText(source, name, r, query)
			if !present {
				if optional {
					return nil
				}
				return []string{"Value is required"}
			}
			if err := convert(destination, value); err != nil {
				return []string{err.Error()}
			}
			return nil
		}
	}
	collection := t
	if optional {
		collection = t.Elem()
	}
	if source != "query" || collection.Kind() != reflect.Slice {
		return nil
	}
	convert := prepareText(collection.Elem())
	if convert == nil {
		return nil
	}
	return func(_ *http.Request, query url.Values, destination reflect.Value) []string {
		values, present := query[name]
		if !present {
			if optional {
				return nil
			}
			return []string{"Value is required"}
		}
		list := reflect.MakeSlice(collection, len(values), len(values))
		var failures []string
		for index, value := range values {
			if err := convert(list.Index(index), value); err != nil {
				failures = append(failures, fmt.Sprintf("Value at index %d %s", index, err))
			}
		}
		if optional {
			pointer := reflect.New(collection)
			pointer.Elem().Set(list)
			destination.Set(pointer)
		} else {
			destination.Set(list)
		}
		return failures
	}
}

func readText(source, name string, r *http.Request, query url.Values) (string, bool) {
	switch source {
	case "route":
		// The wildcard is known to be matched. A multi-segment wildcard can
		// legitimately contain an empty string.
		return r.PathValue(name), true
	case "query":
		if values := query[name]; len(values) != 0 {
			return values[0], true
		}
	case "header":
		if values := r.Header.Values(name); len(values) != 0 {
			return values[0], true
		}
	case "cookie":
		if cookie, err := r.Cookie(name); err == nil {
			return cookie.Value, true
		}
	}
	return "", false
}

func (schema *bodySchema) bindBody(r *http.Request, _ url.Values, destination reflect.Value) []string {
	optional := schema.optional
	var data []byte
	if r.Body != nil {
		var err error
		data, err = io.ReadAll(r.Body)
		if err != nil {
			return []string{"Unable to read request body"}
		}
	}
	data = bytes.Trim(data, " \t\r\n")
	if len(data) == 0 {
		if optional {
			return nil
		}
		return []string{"JSON body is required"}
	}
	if contentTypes := r.Header.Values("Content-Type"); len(contentTypes) > 0 {
		mediaType, _, err := mime.ParseMediaType(contentTypes[0])
		if err != nil || mediaType != "application/json" {
			return []string{"Content-Type must be application/json"}
		}
	}
	if bytes.Equal(data, []byte("null")) {
		if optional {
			return nil
		}
		return []string{"JSON body must not be null"}
	}
	if err := json.Unmarshal(data, destination.Addr().Interface()); err != nil {
		if mismatch, ok := err.(*json.UnmarshalTypeError); ok {
			if mismatch.Field != "" {
				return []string{fmt.Sprintf("Incorrect JSON type for %s", mismatch.Field)}
			}
			return []string{"JSON body has an incorrect type"}
		}
		return []string{"Invalid JSON body"}
	}
	return schema.validate(data)
}

func (plan bindingPlan) bind(r *http.Request, destination reflect.Value) *ProblemDetails {
	query, queryError := url.ParseQuery(r.URL.RawQuery)
	var fields map[string][]string
	for _, field := range plan {
		if failures := field.bind(r, query, destination.Field(field.index)); len(failures) > 0 {
			if fields == nil {
				fields = make(map[string][]string)
			}
			fields[field.name] = failures
		}
	}
	if queryError == nil && len(fields) == 0 {
		return nil
	}
	detail := "Request binding failed"
	if queryError != nil {
		detail += ": malformed query string"
	}
	failure := problem(http.StatusBadRequest, detail, fields)
	return &failure
}
