package graphql

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
)

func MarshalFloat(f float64) Marshaler {
	return WriterFunc(func(w io.Writer) {
		fmt.Fprintf(w, "%g", f)
	})
}

func UnmarshalFloat(v any) (float64, error) {
	switch v := v.(type) {
	case string:
		return strconv.ParseFloat(v, 64)
	case int:
		return float64(v), nil
	case int64:
		return float64(v), nil
	case float64:
		return v, nil
	case json.Number:
		return strconv.ParseFloat(string(v), 64)
	case nil:
		return 0, nil
	default:
		return 0, fmt.Errorf("%T is not an float", v)
	}
}

func MarshalFloatContext(f float64) ContextMarshaler {
	return ContextWriterFunc(func(ctx context.Context, w io.Writer) error {
		if math.IsInf(f, 0) || math.IsNaN(f) {
			return errors.New("cannot marshal infinite no NaN float values")
		}
		fmt.Fprintf(w, "%g", f)
		return nil
	})
}

// UnmarshalFloatContext reads a Float input. It refuses NaN and the
// infinities, which a string such as "NaN" or "Infinity" would otherwise
// become: Float is a finite number on input as it is on output.
func UnmarshalFloatContext(ctx context.Context, v any) (float64, error) {
	f, err := UnmarshalFloat(v)
	if err != nil {
		return 0, err
	}
	if math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, fmt.Errorf("%v is not a finite float", v)
	}
	return f, nil
}
