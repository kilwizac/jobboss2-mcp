// Package jsonvalue parses and serializes JSON the way JavaScript's JSON.parse and
// JSON.stringify do. Objects keep their key order, with integer-like keys first in
// ascending order, numbers are float64 values, and output escapes only what
// JSON.stringify escapes.
//
// A Value is nil, bool, float64, string, []any, or *Object.
package jsonvalue

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object is a JSON object that preserves JavaScript property order.
type Object struct {
	keys   []string
	values map[string]any
}

// NewObject returns an empty object.
func NewObject() *Object {
	return &Object{values: map[string]any{}}
}

// Len returns the number of keys.
func (o *Object) Len() int {
	if o == nil {
		return 0
	}
	return len(o.keys)
}

// Keys returns the keys in order. Callers must not modify the result.
func (o *Object) Keys() []string {
	if o == nil {
		return nil
	}
	return o.keys
}

// Get returns the value stored under key.
func (o *Object) Get(key string) (any, bool) {
	if o == nil {
		return nil, false
	}
	value, ok := o.values[key]
	return value, ok
}

// Has reports whether key is present.
func (o *Object) Has(key string) bool {
	_, ok := o.Get(key)
	return ok
}

// Set stores value under key. A new key is placed where JavaScript would put it,
// and an existing key keeps its position.
func (o *Object) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; ok {
		o.values[key] = value
		return
	}
	o.values[key] = value
	index, ok := arrayIndex(key)
	if !ok {
		o.keys = append(o.keys, key)
		return
	}
	position := 0
	for position < len(o.keys) {
		other, isIndex := arrayIndex(o.keys[position])
		if !isIndex || other > index {
			break
		}
		position++
	}
	o.keys = append(o.keys, "")
	copy(o.keys[position+1:], o.keys[position:])
	o.keys[position] = key
}

// MarshalJSON implements json.Marshaler.
func (o *Object) MarshalJSON() ([]byte, error) {
	return Marshal(o)
}

// UnmarshalJSON implements json.Unmarshaler.
func (o *Object) UnmarshalJSON(data []byte) error {
	value, err := Parse(data)
	if err != nil {
		return err
	}
	object, ok := value.(*Object)
	if !ok {
		return errors.New("jsonvalue: expected a JSON object")
	}
	*o = *object
	return nil
}

func arrayIndex(key string) (uint64, bool) {
	if key == "" || len(key) > 10 || (len(key) > 1 && key[0] == '0') {
		return 0, false
	}
	var value uint64
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		value = value*10 + uint64(c-'0')
	}
	return value, value < math.MaxUint32
}

// Parse decodes one JSON value. Duplicate keys keep the last value.
func Parse(data []byte) (any, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	value, err := parseValue(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("jsonvalue: unexpected data after the JSON value")
	}
	return value, nil
}

func parseValue(decoder *json.Decoder) (any, error) {
	token, err := decoder.Token()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.ErrUnexpectedEOF
		}
		return nil, err
	}
	switch token := token.(type) {
	case json.Delim:
		switch token {
		case '{':
			object := NewObject()
			for decoder.More() {
				keyToken, err := decoder.Token()
				if err != nil {
					return nil, err
				}
				key, ok := keyToken.(string)
				if !ok {
					return nil, errors.New("jsonvalue: object key is not a string")
				}
				value, err := parseValue(decoder)
				if err != nil {
					return nil, err
				}
				object.Set(key, value)
			}
			if _, err := decoder.Token(); err != nil {
				return nil, err
			}
			return object, nil
		case '[':
			array := []any{}
			for decoder.More() {
				value, err := parseValue(decoder)
				if err != nil {
					return nil, err
				}
				array = append(array, value)
			}
			if _, err := decoder.Token(); err != nil {
				return nil, err
			}
			return array, nil
		default:
			return nil, fmt.Errorf("jsonvalue: unexpected delimiter %q", token)
		}
	case json.Number:
		number, err := strconv.ParseFloat(token.String(), 64)
		if err != nil && !errors.Is(err, strconv.ErrRange) {
			return nil, err
		}
		return number, nil
	default:
		return token, nil
	}
}

// Marshal encodes value like JSON.stringify(value).
func Marshal(value any) ([]byte, error) {
	var buffer bytes.Buffer
	if err := encode(&buffer, value, "", ""); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

// MarshalIndent encodes value like JSON.stringify(value, null, indent).
func MarshalIndent(value any, indent string) ([]byte, error) {
	var buffer bytes.Buffer
	if err := encode(&buffer, value, indent, ""); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}

func encode(buffer *bytes.Buffer, value any, indent, prefix string) error {
	switch value := value.(type) {
	case nil:
		buffer.WriteString("null")
	case bool:
		buffer.WriteString(strconv.FormatBool(value))
	case float64:
		if math.IsNaN(value) || math.IsInf(value, 0) {
			buffer.WriteString("null")
		} else {
			buffer.WriteString(FormatNumber(value))
		}
	case string:
		writeString(buffer, value)
	case []any:
		if len(value) == 0 {
			buffer.WriteString("[]")
			return nil
		}
		inner := prefix + indent
		buffer.WriteByte('[')
		for i, item := range value {
			if i > 0 {
				buffer.WriteByte(',')
			}
			newline(buffer, indent, inner)
			if err := encode(buffer, item, indent, inner); err != nil {
				return err
			}
		}
		newline(buffer, indent, prefix)
		buffer.WriteByte(']')
	case *Object:
		if value.Len() == 0 {
			buffer.WriteString("{}")
			return nil
		}
		inner := prefix + indent
		buffer.WriteByte('{')
		for i, key := range value.keys {
			if i > 0 {
				buffer.WriteByte(',')
			}
			newline(buffer, indent, inner)
			writeString(buffer, key)
			buffer.WriteByte(':')
			if indent != "" {
				buffer.WriteByte(' ')
			}
			if err := encode(buffer, value.values[key], indent, inner); err != nil {
				return err
			}
		}
		newline(buffer, indent, prefix)
		buffer.WriteByte('}')
	default:
		return fmt.Errorf("jsonvalue: cannot encode %T", value)
	}
	return nil
}

func newline(buffer *bytes.Buffer, indent, prefix string) {
	if indent == "" {
		return
	}
	buffer.WriteByte('\n')
	buffer.WriteString(prefix)
}

const hexDigits = "0123456789abcdef"

func writeString(buffer *bytes.Buffer, value string) {
	buffer.WriteByte('"')
	for i := 0; i < len(value); {
		c := value[i]
		if c >= utf8.RuneSelf {
			r, size := utf8.DecodeRuneInString(value[i:])
			if r == utf8.RuneError && size == 1 {
				buffer.WriteString("\ufffd")
			} else {
				buffer.WriteString(value[i : i+size])
			}
			i += size
			continue
		}
		switch c {
		case '"':
			buffer.WriteString("\\\"")
		case '\\':
			buffer.WriteString("\\\\")
		case '\b':
			buffer.WriteString("\\b")
		case '\f':
			buffer.WriteString("\\f")
		case '\n':
			buffer.WriteString("\\n")
		case '\r':
			buffer.WriteString("\\r")
		case '\t':
			buffer.WriteString("\\t")
		default:
			if c < 0x20 {
				buffer.WriteString("\\u00")
				buffer.WriteByte(hexDigits[c>>4])
				buffer.WriteByte(hexDigits[c&0xf])
			} else {
				buffer.WriteByte(c)
			}
		}
		i++
	}
	buffer.WriteByte('"')
}

// FormatNumber formats a finite number like JavaScript's Number.prototype.toString.
func FormatNumber(value float64) string {
	if value == 0 {
		return "0"
	}
	if math.IsNaN(value) {
		return "NaN"
	}
	if math.IsInf(value, 1) {
		return "Infinity"
	}
	if math.IsInf(value, -1) {
		return "-Infinity"
	}
	abs := math.Abs(value)
	if abs >= 1e-6 && abs < 1e21 {
		return strconv.FormatFloat(value, 'f', -1, 64)
	}
	formatted := strconv.FormatFloat(value, 'e', -1, 64)
	mantissa, exponent, _ := strings.Cut(formatted, "e")
	sign := exponent[0]
	digits := exponent[1:]
	for len(digits) > 1 && digits[0] == '0' {
		digits = digits[1:]
	}
	return mantissa + "e" + string(sign) + digits
}

// String formats a scalar value like JavaScript's String(value).
func String(value any) string {
	switch value := value.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(value)
	case float64:
		return FormatNumber(value)
	case string:
		return value
	default:
		return fmt.Sprint(value)
	}
}

// Equal reports whether two values are deeply equal, ignoring object key order.
func Equal(left, right any) bool {
	switch left := left.(type) {
	case *Object:
		right, ok := right.(*Object)
		if !ok || left.Len() != right.Len() {
			return false
		}
		for _, key := range left.keys {
			other, ok := right.values[key]
			if !ok || !Equal(left.values[key], other) {
				return false
			}
		}
		return true
	case []any:
		right, ok := right.([]any)
		if !ok || len(left) != len(right) {
			return false
		}
		for i := range left {
			if !Equal(left[i], right[i]) {
				return false
			}
		}
		return true
	default:
		return left == right
	}
}
