package graphql

import (
	"encoding/json"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestString(t *testing.T) {
	t.Run("marshal", func(t *testing.T) {
		assert.Equal(t, `"hello"`, m2s(MarshalString("hello")))
		assert.Equal(t, `"he\tllo"`, m2s(MarshalString("he\tllo")))
		assert.Equal(t, `"he\tllo"`, m2s(MarshalString("he	llo")))
		assert.Equal(t, `"he\nllo"`, m2s(MarshalString("he\nllo")))
		assert.Equal(t, `"he\r\nllo"`, m2s(MarshalString("he\r\nllo")))
		assert.Equal(t, `"he\\llo"`, m2s(MarshalString(`he\llo`)))
		assert.Equal(
			t,
			`"quotes\"nested\"in\"quotes\""`,
			m2s(MarshalString(`quotes"nested"in"quotes"`)),
		)
		assert.Equal(t, `"\u0000"`, m2s(MarshalString("\u0000")))
		assert.Equal(t, `"\u0000"`, m2s(MarshalString("\u0000")))
		assert.Equal(t, "\"\U000fe4ed\"", m2s(MarshalString("\U000fe4ed")))
	})

	t.Run("marshal invalid UTF-8", func(t *testing.T) {
		for name, tt := range map[string]struct{ in, want string }{
			"only":             {"\xff", `"\ufffd"`},
			"cut at the end":   {"Zo\u00eb"[:3], `"Zo\ufffd"`},
			"at the start":     {"\x80ab", `"\ufffdab"`},
			"several bytes":    {"a\xe2\x82b", `"a\ufffd\ufffdb"`},
			"next to escapes":  {"\n\xff\"\xff", `"\n\ufffd\"\ufffd"`},
			"replacement char": {"a\ufffdb", "\"a\ufffdb\""},
		} {
			t.Run(name, func(t *testing.T) {
				got := m2s(MarshalString(tt.in))
				assert.Equal(t, tt.want, got)
				assert.True(t, utf8.ValidString(got))
			})
		}
	})

	t.Run("unmarshal", func(t *testing.T) {
		assert.Equal(t, "123", mustUnmarshalString(t, "123"))
		assert.Equal(t, "123", mustUnmarshalString(t, 123))
		assert.Equal(t, "123", mustUnmarshalString(t, int64(123)))
		assert.Equal(t, "123", mustUnmarshalString(t, float64(123)))
		assert.Equal(t, "123", mustUnmarshalString(t, json.Number("123")))
		assert.Equal(t, "true", mustUnmarshalString(t, true))
		assert.Equal(t, "false", mustUnmarshalString(t, false))
		assert.Empty(t, mustUnmarshalString(t, nil))
	})
}

func mustUnmarshalString(t *testing.T, v any) string {
	t.Helper()
	res, err := UnmarshalString(v)
	require.NoError(t, err)
	return res
}
