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

func Decode(data []byte, v any) error {
	return decode(data, v, false)
}

func DecodeRecord(data []byte, v any) error {
	return decode(data, v, true)
}

func IsTruncatedObject(data []byte) bool {
	if !bytes.HasPrefix(bytes.TrimLeft(data, " \t\r\n"), []byte("{")) {
		return false
	}
	var raw json.RawMessage
	return errors.Is(json.NewDecoder(bytes.NewReader(data)).Decode(&raw), io.ErrUnexpectedEOF)
}

func DecodeOpen(data []byte, v any) error {
	if err := validate(data, nil, false); err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func validate(data []byte, t reflect.Type, record bool) error {
	if !utf8.Valid(data) {
		return errors.New("not valid UTF-8")
	}
	if err := checkSurrogates(data); err != nil {
		return err
	}
	return checkKeys(data, t, record)
}

func decode(data []byte, v any, record bool) error {
	if err := validate(data, reflect.TypeOf(v).Elem(), record); err != nil {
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

func checkSurrogates(data []byte) error {
	for i := 0; i+6 <= len(data); i++ {
		if data[i] != '\\' {
			continue
		}
		if data[i+1] != 'u' {
			i++
			continue
		}
		unit, err := strconv.ParseUint(string(data[i+2:i+6]), 16, 16)
		if err != nil {
			return fmt.Errorf("invalid Unicode escape at byte %d: %w", i+1, err)
		}
		if unit >= 0xd800 && unit <= 0xdfff {
			if unit >= 0xdc00 || i+12 > len(data) || data[i+6] != '\\' || data[i+7] != 'u' {
				return fmt.Errorf("unpaired UTF-16 surrogate at byte %d", i+1)
			}
			low, err := strconv.ParseUint(string(data[i+8:i+12]), 16, 16)
			if err != nil || low < 0xdc00 || low > 0xdfff {
				return fmt.Errorf("unpaired UTF-16 surrogate at byte %d", i+1)
			}
			i += 6
		}
		i += 5
	}
	return nil
}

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

func checkKeys(data []byte, t reflect.Type, record bool) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var groups map[string]string
	if record {
		groups = make(map[string]string)
	}
	if err := walk(dec, t, "$", groups, true); err != nil {
		return explain(err)
	}
	return nil
}

var rawMessage = reflect.TypeFor[json.RawMessage]()

func walk(dec *json.Decoder, t reflect.Type, path string, groups map[string]string, allowNull bool) error {
	nullable := groups != nil && allowNull && t != nil && t.Kind() == reflect.Pointer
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
			childAllowNull := true
			if t != nil {
				switch t.Kind() {
				case reflect.Struct:
					f, ok := fieldByExactName(t, key)
					if !ok {
						return fmt.Errorf("unknown field %q at %s", key, path)
					}
					child = f.Type
					childAllowNull = f.Tag.Get("nullable") != "no"
				case reflect.Map:
					child = t.Elem()
				}
			}
			if err := walk(dec, child, path+"."+key, groups, childAllowNull); err != nil {
				return err
			}
		}
		if groups != nil && t != nil && t.Kind() == reflect.Struct {
			for _, f := range reflect.VisibleFields(t) {
				name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
				if name == "" {
					name = f.Name
				}
				if !f.IsExported() || f.Anonymous || name == "-" || opts == "omitempty" || f.Tag.Get("added") != "" {
					continue
				}
				if group := f.Tag.Get("group"); group != "" {
					missing, known := groups[group]
					if !known {
						if !seen[name] {
							missing = path + "." + name
						}
						groups[group] = missing
					} else if missing != "" && seen[name] {
						return fmt.Errorf("incomplete %s: missing %s", group, missing)
					} else if missing == "" && !seen[name] {
						return fmt.Errorf("incomplete %s: missing %s.%s", group, path, name)
					}
				} else if !seen[name] {
					return fmt.Errorf("missing field %q at %s", name, path)
				}
			}
		}
	case '[':
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for i := 0; dec.More(); i++ {
			if err := walk(dec, elem, path+"["+strconv.Itoa(i)+"]", groups, true); err != nil {
				return err
			}
		}
	}
	_, err = dec.Token()
	return err
}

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
