// Package strictjson reads JSON the way EvalSpan reads every file and reply
// it doesn't control: an unknown field, a duplicate key or anything after the
// value is an error that names the problem, never silently ignored.
package strictjson

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Decode reads exactly one JSON value from data into v. Field names must
// match exactly: encoding/json would otherwise accept "Name" for "name".
// Bytes that aren't UTF-8 are refused, not replaced with U+FFFD.
func Decode(data []byte, v any) error {
	if !utf8.Valid(data) {
		return errors.New("not valid UTF-8")
	}
	if err := checkKeys(data, reflect.TypeOf(v).Elem()); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return explain(err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// explain turns encoding/json's errors into messages that name the field.
func explain(err error) error {
	var typeErr *json.UnmarshalTypeError
	if errors.As(err, &typeErr) {
		want := jsonKind(typeErr.Type.Kind().String())
		if typeErr.Field == "" {
			return fmt.Errorf("must be %s, not %s", want, typeErr.Value)
		}
		return fmt.Errorf("field %q must be %s, not %s", typeErr.Field, want, typeErr.Value)
	}
	var syntaxErr *json.SyntaxError
	if errors.As(err, &syntaxErr) {
		return fmt.Errorf("not valid JSON at byte %d: %w", syntaxErr.Offset, err)
	}
	if errors.Is(err, io.EOF) {
		return errors.New("no JSON value")
	}
	msg := strings.TrimPrefix(err.Error(), "json: ")
	return errors.New(msg)
}

func jsonKind(k string) string {
	switch k {
	case "slice", "array":
		return "a list"
	case "struct", "map":
		return "an object"
	case "int", "int64", "float64":
		return "a number"
	default:
		return "a " + k
	}
}

// checkKeys walks the tokens of data beside the type they decode into, and
// refuses a key repeated in one object or one that matches no field exactly,
// naming its path.
func checkKeys(data []byte, t reflect.Type) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if err := walk(dec, t, "$"); err != nil {
		return explain(err)
	}
	return nil
}

var rawMessage = reflect.TypeFor[json.RawMessage]()

// walk reads one value. t is the Go type it decodes into, or nil when the
// value is untyped and its keys aren't checked against fields. A value kept
// raw is skipped whole: it is passed on unchanged, so it isn't read here.
func walk(dec *json.Decoder, t reflect.Type, path string) error {
	nullable := t != nil && t.Kind() == reflect.Pointer
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == rawMessage {
		var skipped json.RawMessage
		return dec.Decode(&skipped)
	}
	if t != nil && t.Kind() == reflect.Interface {
		t = nil
	}
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	// encoding/json silently leaves primitive fields unchanged for null.
	if tok == nil && t != nil && !nullable {
		return fmt.Errorf("%s must be %s, not null", path, jsonKind(t.Kind().String()))
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		seen := map[string]bool{}
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := keyTok.(string)
			if seen[key] {
				return fmt.Errorf("duplicate key %q at %s", key, path)
			}
			seen[key] = true
			var child reflect.Type
			if t != nil {
				switch t.Kind() {
				case reflect.Struct:
					f, ok := fieldByExactName(t, key)
					if !ok {
						return fmt.Errorf("unknown field %q at %s", key, path)
					}
					child = f.Type
				case reflect.Map:
					child = t.Elem()
				}
			}
			if err := walk(dec, child, path+"."+key); err != nil {
				return err
			}
		}
	case '[':
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i := 0; dec.More(); i++ {
			if err := walk(dec, elem, path+"["+strconv.Itoa(i)+"]"); err != nil {
				return err
			}
		}
	}
	_, err = dec.Token() // closing delimiter
	return err
}

// fieldByExactName finds the exported struct field whose JSON name is key.
func fieldByExactName(t reflect.Type, key string) (reflect.StructField, bool) {
	for _, f := range reflect.VisibleFields(t) {
		if !f.IsExported() || f.Anonymous {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		if name == key {
			return f, true
		}
	}
	return reflect.StructField{}, false
}
