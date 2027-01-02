package templates

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestImportsWithSections(t *testing.T) {
	s := &Imports{imports: []*Import{
		{Name: "fox", Path: "app/fox", Alias: "fox"},
		{Name: "hen", Path: "app/hen", Alias: "hen"},
		{Name: "fmt", Path: "fmt", Alias: "fmt"},
		{Name: "model", Path: "app/model", Alias: "model1"},
	}}
	require.Equal(t, s.String(), s.withSections(nil))
	require.Equal(t, `"fmt"

// slot 00
model1 "app/model"
// slot 01
// slot 02
"app/hen"

"app/fox"
`, s.withSections([]ImportSection{
		{Comment: "slot 00", Paths: []string{"app/model"}},
		{Comment: "slot 01", Paths: []string{"app/unused"}},
		{Comment: "slot 02", Paths: []string{"app/hen", "app/fox"}},
	}))
}
