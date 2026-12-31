package dal

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strconv"
	"time"
)

// storageDateTime is the format Shopware stores dates in, always in UTC
// (Defaults::STORAGE_DATE_TIME_FORMAT).
const storageDateTime = "2006-01-02 15:04:05.000"

// Names Shopware uses in several places of a request or response.
const (
	keyType   = "type"
	typeCount = "count"
)

// encoder is a part of a criteria that can write itself into the request body.
// The path is the place in the body, in the notation Shopware uses for its own
// errors ("/filter/0/queries/1").
type encoder interface {
	payload(path string) (map[string]any, error)
}

// payloads encodes a list of parts.
func payloads[E encoder](path string, parts []E) ([]map[string]any, error) {
	list := make([]map[string]any, len(parts))
	for i, part := range parts {
		body, err := part.payload(path + "/" + strconv.Itoa(i))
		if err != nil {
			return nil, err
		}
		list[i] = body
	}
	return list, nil
}

func marshal(part encoder) ([]byte, error) {
	body, err := part.payload("")
	if err != nil {
		return nil, err
	}
	return json.Marshal(body)
}

// scalar is a value a field is compared with. It is encoded when the filter is
// created: a variable behind a pointer can change later, the filter does not.
// The zero value is a value that is not set.
type scalar struct {
	raw     json.RawMessage
	problem string // reported when the criteria is encoded
}

// newScalar encodes a value. It has the type any, so the compiler cannot refuse
// a list or an object. A nil pointer is a problem too: it is usually an optional
// input that is not set, not a search for null.
func newScalar(value any) scalar {
	switch t := value.(type) {
	case nil:
		return scalar{raw: json.RawMessage("null")}
	case time.Time:
		value = t.UTC().Format(storageDateTime)
	case *time.Time:
		if t != nil {
			value = t.UTC().Format(storageDateTime)
		}
	case []byte: // JSON would be base64 text
		return scalar{problem: "a single value is needed, got []uint8"}
	}

	raw, err := json.Marshal(value)
	switch {
	case err != nil:
		return scalar{problem: err.Error()}
	case raw[0] == '[' || raw[0] == '{':
		return scalar{problem: fmt.Sprintf("a single value is needed, got %T", value)}
	case isNull(raw):
		return scalar{problem: fmt.Sprintf("the value is a nil %T, add it only if it is set", value)}
	}
	if date, ok := ownTime(value, raw); ok {
		return newScalar(date)
	}
	return scalar{raw: raw}
}

// ownTime returns the time of a type that is not a time.Time but is encoded like
// one, for example a struct that embeds it. A string is not a time, and a type
// that writes another format, such as "2006-01-02", keeps it.
func ownTime(value any, raw json.RawMessage) (time.Time, bool) {
	kind := reflect.TypeOf(value)
	for kind.Kind() == reflect.Pointer {
		kind = kind.Elem()
	}
	if kind.Kind() == reflect.String {
		return time.Time{}, false
	}
	date, err := time.Parse(`"`+time.RFC3339+`"`, string(raw))
	return date, err == nil
}

// optional is newScalar for a bound, where nil means that it is not set.
func optional(value any) scalar {
	if value == nil {
		return scalar{}
	}
	return newScalar(value)
}

func (s scalar) isSet() bool { return s.raw != nil || s.problem != "" }

func (s scalar) encode(path string) (json.RawMessage, error) {
	if s.problem != "" {
		return nil, invalid(path, "%s", s.problem)
	}
	return s.raw, nil
}

func isNull(raw json.RawMessage) bool { return string(raw) == "null" }

// invalid returns an error that names the place in the request body.
func invalid(path, format string, args ...any) error {
	msg := fmt.Sprintf(format, args...)
	if path != "" {
		msg = path + ": " + msg
	}
	return errors.New("dal: " + msg)
}
