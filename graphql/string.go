package graphql

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
)

const encodeHex = "0123456789ABCDEF"

// MarshalString marshals s as a JSON string.
//
// It is kept out of the inliner: generated code calls it from every object
// marshaler, for __typename, and each inlined copy compiles a copy of its
// closure. On a schema with 8,000 fields, keeping this and the scalar field
// context constructor of the time out of the inliner took the memory to compile
// the generated package from 8.0 to 7.1 GB, while a full introspection query on
// that schema got about 2% slower and a typical query no slower.
//
//go:noinline
func MarshalString(s string) Marshaler {
	return WriterFunc(func(w io.Writer) {
		writeQuotedString(w, s)
	})
}

func writeQuotedString(w io.Writer, s string) {
	start := 0
	io.WriteString(w, `"`)

	for i, c := range s {
		if c < 0x20 || c == '\\' || c == '"' {
			io.WriteString(w, s[start:i])

			switch c {
			case '\t':
				io.WriteString(w, `\t`)
			case '\r':
				io.WriteString(w, `\r`)
			case '\n':
				io.WriteString(w, `\n`)
			case '\\':
				io.WriteString(w, `\\`)
			case '"':
				io.WriteString(w, `\"`)
			default:
				io.WriteString(w, `\u00`)
				w.Write([]byte{encodeHex[c>>4], encodeHex[c&0xf]})
			}

			start = i + 1
		}
	}

	io.WriteString(w, s[start:])
	io.WriteString(w, `"`)
}

func UnmarshalString(v any) (string, error) {
	switch v := v.(type) {
	case string:
		return v, nil
	case int:
		return strconv.Itoa(v), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), nil
	case json.Number:
		return string(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case nil:
		return "", nil
	default:
		return "", fmt.Errorf("%T is not a string", v)
	}
}
