package graphql

import (
	"bytes"
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFloat(t *testing.T) {
	assert.Equal(t, "123", m2s(MarshalFloat(123)))
	assert.Equal(t, "1.2345678901", m2s(MarshalFloat(1.2345678901)))
	assert.Equal(t, "1.2345678901234567", m2s(MarshalFloat(1.234567890123456789)))
	assert.Equal(t, "1.2e+20", m2s(MarshalFloat(1.2e+20)))
	assert.Equal(t, "1.2e-20", m2s(MarshalFloat(1.2e-20)))
}

func m2s(m Marshaler) string {
	var b bytes.Buffer
	m.MarshalGQL(&b)
	return b.String()
}

func TestUnmarshalFloatContext(t *testing.T) {
	ctx := context.Background()

	t.Run("finite values", func(t *testing.T) {
		cases := map[string]struct {
			input any
			want  float64
		}{
			"float64":     {input: 1.5, want: 1.5},
			"int":         {input: 3, want: 3},
			"int64":       {input: int64(-3), want: -3},
			"json.Number": {input: json.Number("1e3"), want: 1000},
			"string":      {input: "0.25", want: 0.25},
			"largest":     {input: math.MaxFloat64, want: math.MaxFloat64},
			"nil":         {input: nil, want: 0},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				got, err := UnmarshalFloatContext(ctx, tc.input)
				require.NoError(t, err)
				assert.InDelta(t, tc.want, got, 0)
			})
		}
	})

	t.Run("NaN and infinities are refused", func(t *testing.T) {
		cases := map[string]struct {
			input   any
			wantErr string
		}{
			"NaN string":       {input: "NaN", wantErr: "NaN is not a finite float"},
			"Inf string":       {input: "Inf", wantErr: "Inf is not a finite float"},
			"-Infinity string": {input: "-Infinity", wantErr: "-Infinity is not a finite float"},
			"lower case":       {input: "infinity", wantErr: "infinity is not a finite float"},
			"NaN float64":      {input: math.NaN(), wantErr: "NaN is not a finite float"},
			"+Inf float64":     {input: math.Inf(1), wantErr: "+Inf is not a finite float"},
		}
		for name, tc := range cases {
			t.Run(name, func(t *testing.T) {
				got, err := UnmarshalFloatContext(ctx, tc.input)
				require.EqualError(t, err, tc.wantErr)
				assert.Zero(t, got)
			})
		}
	})

	t.Run("a number too large for a float64 is still an error", func(t *testing.T) {
		_, err := UnmarshalFloatContext(ctx, json.Number("1e999"))
		require.Error(t, err)
	})
}
