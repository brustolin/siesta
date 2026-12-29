package siesta

import (
	"encoding"
	"fmt"
	"reflect"
	"strconv"
)

var textUnmarshalerType = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()

type textConverter func(reflect.Value, string) error

// prepareText selects the conversion once for an addressable destination.
func prepareText(t reflect.Type) textConverter {
	if t.Kind() == reflect.Pointer {
		// A pointer is populated only when its source is present.
		if t.Elem().Kind() == reflect.Pointer {
			return nil
		}
		convert := prepareText(t.Elem())
		if convert == nil {
			return nil
		}
		return func(destination reflect.Value, input string) error {
			value := reflect.New(t.Elem())
			if err := convert(value.Elem(), input); err != nil {
				return err
			}
			destination.Set(value)
			return nil
		}
	}
	if reflect.PointerTo(t).Implements(textUnmarshalerType) {
		return func(destination reflect.Value, input string) error {
			if err := destination.Addr().Interface().(encoding.TextUnmarshaler).UnmarshalText([]byte(input)); err != nil {
				return fmt.Errorf("must be a valid %s", t)
			}
			return nil
		}
	}
	switch t.Kind() {
	case reflect.String:
		return func(destination reflect.Value, input string) error { destination.SetString(input); return nil }
	case reflect.Bool:
		return func(destination reflect.Value, input string) error {
			value, err := strconv.ParseBool(input)
			if err != nil {
				return fmt.Errorf("must be a boolean")
			}
			destination.SetBool(value)
			return nil
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		bits := t.Bits()
		return func(destination reflect.Value, input string) error {
			value, err := strconv.ParseInt(input, 10, bits)
			if err != nil {
				return fmt.Errorf("must be an integer within the %d-bit range", bits)
			}
			destination.SetInt(value)
			return nil
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		bits := t.Bits()
		return func(destination reflect.Value, input string) error {
			value, err := strconv.ParseUint(input, 10, bits)
			if err != nil {
				return fmt.Errorf("must be an unsigned integer within the %d-bit range", bits)
			}
			destination.SetUint(value)
			return nil
		}
	case reflect.Float32, reflect.Float64:
		bits := t.Bits()
		return func(destination reflect.Value, input string) error {
			value, err := strconv.ParseFloat(input, bits)
			if err != nil {
				return fmt.Errorf("must be a valid %d-bit number", bits)
			}
			destination.SetFloat(value)
			return nil
		}
	default:
		return nil
	}
}
