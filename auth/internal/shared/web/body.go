package web

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"

	"github.com/ingogascher/go-service-kit/jsonhttp"
)

// ErrUnknownField: the body names a field the contract of the route does not name (also one that differs from a known
// field only in case).
var ErrUnknownField = errors.New("web: unknown field in the body")

// Decode reads the JSON body of a route of the auth service into the struct v points to. Every field of the body must
// be one of the JSON names of v, exactly as written; a body with another field is ErrUnknownField and fills nothing.
// Otherwise it reads like jsonhttp.Decode (a field twice: the last value counts).
func Decode(r *http.Request, v any) error {
	var raw json.RawMessage
	if err := jsonhttp.Decode(r, MaxBodyBytes, &raw); err != nil {
		return err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	known := fieldNames(reflect.TypeOf(v).Elem())
	for name := range fields {
		if !known[name] {
			return ErrUnknownField
		}
	}
	return json.Unmarshal(raw, v)
}

// fieldNames are the JSON names of the fields of the struct type.
func fieldNames(t reflect.Type) map[string]bool {
	names := map[string]bool{}
	for f := range t.Fields() {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" || !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		names[name] = true
	}
	return names
}
