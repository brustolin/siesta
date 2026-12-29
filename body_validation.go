package siesta

import (
	"bytes"
	"encoding/json"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode"
)

// bodySchema describes the JSON shape that can be checked for presence. It is
// built at route registration and shared read-only by requests.
type bodySchema struct {
	optional bool
	kind     reflect.Kind
	fields   []bodyProperty
	element  *bodySchema
	length   int
}

type bodyProperty struct {
	name   string
	schema *bodySchema
}

func compileBodySchema(t reflect.Type, cache map[reflect.Type]*bodySchema) *bodySchema {
	if schema, ok := cache[t]; ok {
		return schema
	}
	schema := &bodySchema{optional: t.Kind() == reflect.Pointer}
	cache[t] = schema
	seen := make(map[reflect.Type]bool)
	for {
		if seen[t] || t.Implements(jsonUnmarshalerType) || reflect.PointerTo(t).Implements(jsonUnmarshalerType) ||
			t.Implements(textUnmarshalerType) || reflect.PointerTo(t).Implements(textUnmarshalerType) {
			return schema
		}
		if t.Kind() != reflect.Pointer {
			break
		}
		seen[t] = true
		t = t.Elem()
	}
	schema.kind = t.Kind()
	switch t.Kind() {
	case reflect.Struct:
		for _, field := range jsonProperties(t) {
			schema.fields = append(schema.fields, bodyProperty{field.name, compileBodySchema(field.typ, cache)})
		}
	case reflect.Array:
		schema.length = t.Len()
		fallthrough
	case reflect.Slice, reflect.Map:
		schema.element = compileBodySchema(t.Elem(), cache)
	}
	return schema
}

type jsonProperty struct {
	name      string
	typ       reflect.Type
	depth     int
	tagged    bool
	order     int
	ambiguous bool
}

// jsonProperties follows encoding/json's field promotion and dominance rules.
// Shallow fields win, then explicitly named fields at the same depth. A tie
// makes the name invisible. Declaration order breaks case-insensitive matches.
func jsonProperties(t reflect.Type) []jsonProperty {
	selected := make(map[string]jsonProperty)
	ancestors := make(map[reflect.Type]bool)
	order := 0
	var visit func(reflect.Type, int)
	visit = func(t reflect.Type, depth int) {
		if ancestors[t] {
			return
		}
		ancestors[t] = true
		defer delete(ancestors, t)
		for i := 0; i < t.NumField(); i++ {
			field := t.Field(i)
			underlying := field.Type
			if underlying.Kind() == reflect.Pointer {
				underlying = underlying.Elem()
			}
			if !field.IsExported() && !(field.Anonymous && underlying.Kind() == reflect.Struct) {
				continue
			}
			tag := field.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if !validJSONName(name) {
				name = ""
			}
			if name == "" && field.Anonymous && underlying.Kind() == reflect.Struct {
				visit(underlying, depth+1)
				continue
			}
			tagged := name != ""
			if !tagged {
				name = field.Name
			}
			candidate := jsonProperty{name: name, typ: field.Type, depth: depth, tagged: tagged, order: order}
			order++
			previous, exists := selected[name]
			if !exists || depth < previous.depth || (depth == previous.depth && tagged && !previous.tagged) {
				selected[name] = candidate
			} else if depth == previous.depth && tagged == previous.tagged {
				previous.ambiguous = true
				selected[name] = previous
			}
		}
	}
	visit(t, 0)
	var fields []jsonProperty
	for _, field := range selected {
		if !field.ambiguous {
			fields = append(fields, field)
		}
	}
	sort.Slice(fields, func(i, j int) bool { return fields[i].order < fields[j].order })
	return fields
}

func validJSONName(name string) bool {
	if name == "" {
		return false
	}
	for _, c := range name {
		if !unicode.IsLetter(c) && !unicode.IsDigit(c) && !strings.ContainsRune("!#$%&()*+-./:;<=>?@[]^_{|}~ ", c) {
			return false
		}
	}
	return true
}

// JSON syntax and destination types have already been checked by json.Unmarshal.
// Inspect the raw values so missing and null can be distinguished from Go zeros.
func (schema *bodySchema) validate(data json.RawMessage) []string {
	var failures []string
	schema.check([]json.RawMessage{data}, "", &failures)
	return failures
}

func (schema *bodySchema) check(values []json.RawMessage, path string, failures *[]string) {
	if len(values) == 0 {
		if !schema.optional {
			*failures = append(*failures, path+" is required")
		}
		return
	}
	last := values[len(values)-1]
	if bytes.Equal(last, []byte("null")) {
		if !schema.optional {
			*failures = append(*failures, path+" must not be null")
		}
		return
	}
	switch schema.kind {
	case reflect.Struct:
		if len(schema.fields) == 0 || last[0] != '{' {
			return
		}
		members := make([][]json.RawMessage, len(schema.fields))
		for _, value := range schema.objectValues(values) {
			readObject(value, func(name string, raw json.RawMessage) {
				if index := schema.fieldIndex(name); index >= 0 {
					members[index] = append(members[index], raw)
				}
			})
		}
		for i, field := range schema.fields {
			name := field.name
			if path != "" {
				name = path + "." + name
			}
			field.schema.check(members[i], name, failures)
		}
	case reflect.Map:
		if last[0] != '{' {
			return
		}
		members := make(map[string]json.RawMessage)
		for _, value := range schema.objectValues(values) {
			readObject(value, func(name string, raw json.RawMessage) { members[name] = raw })
		}
		keys := make([]string, 0, len(members))
		for key := range members {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			schema.element.check([]json.RawMessage{members[key]}, path+"["+strconv.Quote(key)+"]", failures)
		}
	case reflect.Array, reflect.Slice:
		if last[0] != '[' {
			return // A byte slice can also be decoded from a JSON string.
		}
		var elements []json.RawMessage
		if err := json.Unmarshal(last, &elements); err != nil {
			return
		}
		if schema.kind == reflect.Array && len(elements) > schema.length {
			elements = elements[:schema.length]
		}
		for i, element := range elements {
			schema.element.check([]json.RawMessage{element}, path+"["+strconv.Itoa(i)+"]", failures)
		}
	}
}

// Repeated object properties can merge when decoding into structs and maps.
// A null resets a map or pointer, while a value struct ignores earlier nulls.
func (schema *bodySchema) objectValues(values []json.RawMessage) []json.RawMessage {
	if schema.optional || schema.kind == reflect.Map {
		for i := len(values) - 2; i >= 0; i-- {
			if bytes.Equal(values[i], []byte("null")) {
				return values[i+1:]
			}
		}
	}
	return values
}

func (schema *bodySchema) fieldIndex(name string) int {
	folded := -1
	for i, field := range schema.fields {
		if name == field.name {
			return i
		}
		if folded < 0 && strings.EqualFold(name, field.name) {
			folded = i
		}
	}
	return folded
}

// Use the decoder to retain member order, including repeated names and casing.
func readObject(data json.RawMessage, member func(string, json.RawMessage)) {
	if len(data) == 0 || data[0] != '{' {
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if _, err := decoder.Token(); err != nil {
		return
	}
	for decoder.More() {
		name, err := decoder.Token()
		if err != nil {
			return
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return
		}
		member(name.(string), value)
	}
}
