package fedruntime_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/plugin/federation/fedruntime"
)

type planet struct{ name string }

func TestIsNilEntity(t *testing.T) {
	t.Parallel()

	var missing *planet
	for name, tc := range map[string]struct {
		entity any
		want   bool
	}{
		"nil interface": {nil, true},
		"nil pointer":   {missing, true},
		"pointer":       {&planet{"earth"}, false},
		"struct value":  {planet{}, false},
		"nil map":       {map[string]any(nil), true},
		"map":           {map[string]any{"name": "earth"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			require.Equal(t, tc.want, fedruntime.IsNilEntity(tc.entity))
		})
	}
}
