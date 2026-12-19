package graphql

import (
	"bytes"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMarshalID(t *testing.T) {
	marshalID := func(s string) string {
		var buf bytes.Buffer
		MarshalID(s).MarshalGQL(&buf)
		return buf.String()
	}

	assert.Equal(t, `"hello"`, marshalID("hello"))
	assert.Equal(t, `"he\tllo"`, marshalID("he\tllo"))
	assert.Equal(t, `"he\tllo"`, marshalID("he	llo"))
	assert.Equal(t, `"he\nllo"`, marshalID("he\nllo"))
	assert.Equal(t, `"he\r\nllo"`, marshalID("he\r\nllo"))
	assert.Equal(t, `"he\\llo"`, marshalID(`he\llo`))
	assert.Equal(t, `"quotes\"nested\"in\"quotes\""`, marshalID(`quotes"nested"in"quotes"`))
	assert.Equal(t, `"\u0000"`, marshalID("\u0000"))
	assert.Equal(t, "\"\U000fe4ed\"", marshalID("\U000fe4ed"))
	assert.Equal(t, "\"\\u001B\"", marshalID("\u001B"))
}

func TestUnmarshalID(t *testing.T) {
	tests := []struct {
		Name        string
		Input       any
		Expected    string
		ShouldError bool
	}{
		{
			Name:     "string",
			Input:    "str",
			Expected: "str",
		},
		{
			Name:     "json.Number float64",
			Input:    json.Number("1.2"),
			Expected: "1.2",
		},
		{
			Name:     "int64",
			Input:    int64(12),
			Expected: "12",
		},
		{
			Name:     "int64 max",
			Input:    math.MaxInt64,
			Expected: "9223372036854775807",
		},
		{
			Name:     "int64 min",
			Input:    math.MinInt64,
			Expected: "-9223372036854775808",
		},
		{
			Name:     "bool true",
			Input:    true,
			Expected: "true",
		},
		{
			Name:     "bool false",
			Input:    false,
			Expected: "false",
		},
		{
			Name:     "nil",
			Input:    nil,
			Expected: "null",
		},
		{
			Name:     "float64",
			Input:    1.234567,
			Expected: "1.234567",
		},
		{
			Name:     "float64 0",
			Input:    0.0,
			Expected: "0.000000",
		},
		{
			Name:     "float64 loss of precision",
			Input:    0.0000005,
			Expected: "0.000000",
		},
		{
			Name:     "float64 rounding up",
			Input:    0.0000006,
			Expected: "0.000001",
		},
		{
			Name:     "float64 negative",
			Input:    -1.234560,
			Expected: "-1.234560",
		},
		{
			Name:     "float64 math.Inf(0)",
			Input:    math.Inf(0),
			Expected: "+Inf",
		},
		{
			Name:     "float64 math.Inf(-1)",
			Input:    math.Inf(-1),
			Expected: "-Inf",
		},
		{
			Name:     "float64 -math.Inf(0)",
			Input:    -math.Inf(0),
			Expected: "-Inf",
		},
		{
			Name:        "not a string",
			Input:       struct{}{},
			ShouldError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.Name, func(t *testing.T) {
			id, err := UnmarshalID(tt.Input)

			assert.Equal(t, tt.Expected, id)
			if tt.ShouldError {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestMarshalIntID(t *testing.T) {
	assert.Equal(t, `"12"`, m2s(MarshalIntID(12)))
	assert.Equal(t, `"-12"`, m2s(MarshalIntID(-12)))
}

func TestUnmarshalIntID(t *testing.T) {
	t.Run("unmarshal integers", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
			want int
		}{
			{"string", "12", 12},
			{"negative string", "-12", -12},
			{"json.Number", json.Number("12"), 12},
			{"negative json.Number", json.Number("-12"), -12},
			{"int", 12, 12},
			{"negative int", -12, -12},
			{"int8", int8(12), 12},
			{"int16", int16(12), 12},
			{"int32", int32(12), 12},
			{"int64", int64(12), 12},
			{"max int64", int64(math.MaxInt64), math.MaxInt64},
			{"min int64", int64(math.MinInt64), math.MinInt64},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := UnmarshalIntID(tc.v)
				require.NoError(t, err)
				assert.Equal(t, tc.want, res)
			})
		}
	})

	t.Run("can't unmarshal non-integers", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
			err  string
		}{
			{"nil", nil, "<nil> is not an int"},
			{"bool", true, "bool is not an int"},
			{"float64", 1.5, "float64 is not an int"},
			{"uint64", uint64(12), "uint64 is not an int"},
			{"string", "abc", `strconv.ParseInt: parsing "abc": invalid syntax`},
			{
				"out of range string",
				"9223372036854775808",
				`strconv.ParseInt: parsing "9223372036854775808": value out of range`,
			},
			{
				"out of range json.Number",
				json.Number("9223372036854775808"),
				`strconv.ParseInt: parsing "9223372036854775808": value out of range`,
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := UnmarshalIntID(tc.v)
				require.EqualError(t, err, tc.err)
				assert.Equal(t, 0, res)
			})
		}
	})
}

func TestMarshalUintID(t *testing.T) {
	assert.Equal(t, `"12"`, m2s(MarshalUintID(12)))
}

func TestUnMarshalUintID(t *testing.T) {
	result, err := UnmarshalUintID("12")
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(12)
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(int64(12))
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(int32(12))
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(int(12))
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(uint32(12))
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	result, err = UnmarshalUintID(uint64(12))
	assert.Equal(t, uint(12), result)
	require.NoError(t, err)

	t.Run("unmarshal other integer types", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
		}{
			{"int8", int8(12)},
			{"int16", int16(12)},
			{"uint", uint(12)},
			{"uint8", uint8(12)},
			{"uint16", uint16(12)},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := UnmarshalUintID(tc.v)
				require.NoError(t, err)
				assert.Equal(t, uint(12), res)
			})
		}
	})

	t.Run("can't unmarshal negative numbers", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
		}{
			{"negative int", -1},
			{"negative int8", int8(-1)},
			{"negative int16", int16(-1)},
			{"negative int32", int32(-1)},
			{"negative int64", int64(-1)},
			{"negative json.Number", json.Number("-1")},
			{"negative string", "-1"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				var uintSignErr *UintSignError

				res, err := UnmarshalUintID(tc.v)
				require.EqualError(t, err, "-1 is an invalid unsigned integer: includes sign")
				require.ErrorAs(t, err, &uintSignErr)
				assert.Equal(t, uint(0), res)
			})
		}
	})

	t.Run("can't unmarshal non-integers", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
			err  string
		}{
			{"nil", nil, "<nil> is not an uint"},
			{"bool", true, "bool is not an uint"},
			{"float64", 1.5, "float64 is not an uint"},
			{"string", "abc", `strconv.ParseUint: parsing "abc": invalid syntax`},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				res, err := UnmarshalUintID(tc.v)
				require.EqualError(t, err, tc.err)
				assert.Equal(t, uint(0), res)
			})
		}
	})
}
