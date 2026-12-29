package siesta

import (
	"reflect"
	"testing"
)

func TestPreparedTextConverter(t *testing.T) {
	type namedInt int8
	for _, test := range []struct {
		name    string
		value   any
		input   string
		wantErr bool
	}{
		{"named integer", namedInt(-128), "-128", false},
		{"positive overflow", namedInt(0), "128", true},
		{"negative overflow", int8(0), "-129", true},
		{"unsigned overflow", uint8(0), "256", true},
		{"decimal integer", int(12), "012", false},
		{"hexadecimal rejected", int(0), "0x12", true},
		{"float overflow", float32(0), "1e100", true},
		{"empty string", "", "", false},
		{"invalid boolean", false, "yes", true},
	} {
		t.Run(test.name, func(t *testing.T) {
			dest := reflect.New(reflect.TypeOf(test.value)).Elem()
			convert := prepareText(dest.Type())
			if convert == nil {
				t.Fatal("converter missing")
			}
			err := convert(dest, test.input)
			if (err != nil) != test.wantErr {
				t.Fatalf("unexpected error %v", err)
			}
			if !test.wantErr && !reflect.DeepEqual(dest.Interface(), test.value) {
				t.Fatalf("got %v; want %v", dest.Interface(), test.value)
			}
		})
	}
}
