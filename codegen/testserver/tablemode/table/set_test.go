package table

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/models"
)

func TestGeneratedSet(t *testing.T) {
	m := map[string]any{"name": "existing"}
	require.EqualError(t, _MapInput_set(&m, "name", 42), "unexpected type int for MapInput.name")
	require.Equal(t, "existing", m["name"])
	require.NoError(t, _MapInput_set(&m, "name", nil))
	require.Equal(t, (*string)(nil), m["name"])
	var in models.OmittableInput
	require.EqualError(
		t,
		_OmittableInput_set(&in, "value", 42),
		"unexpected type int for OmittableInput.value",
	)
	require.False(t, in.Value.IsSet())
	require.NoError(t, _OmittableInput_set(&in, "value", nil))
	require.True(t, in.Value.IsSet())
	require.Nil(t, in.Value.Value())
}
