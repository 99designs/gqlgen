package resolvergen

import (
	"cmp"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReuseSignature(t *testing.T) {
	const generated = "(ctx context.Context, obj *model.User, first int) (*model.Page, error)"
	tests := map[string]struct {
		generated string // defaults to generated
		prev      string
		want      string
	}{
		"no previous signature": {
			prev: "",
			want: generated,
		},
		"single line unchanged": {
			prev: generated,
			want: generated,
		},
		"multiline parameters unchanged": {
			prev: "(\n\tctx context.Context,\n\tobj *model.User,\n\tfirst int,\n) (*model.Page, error)",
			want: "(\n\tctx context.Context,\n\tobj *model.User,\n\tfirst int,\n) (*model.Page, error)",
		},
		"multiline results unchanged": {
			prev: "(ctx context.Context, obj *model.User, first int) (\n\t*model.Page,\n\terror,\n)",
			want: "(ctx context.Context, obj *model.User, first int) (\n\t*model.Page,\n\terror,\n)",
		},
		"comments kept": {
			prev: "(\n\tctx context.Context, // request scope\n\tobj *model.User,\n\tfirst int, /* page size */\n) (*model.Page, error)",
			want: "(\n\tctx context.Context, // request scope\n\tobj *model.User,\n\tfirst int, /* page size */\n) (*model.Page, error)",
		},
		"stale parameter": {
			prev: "(\n\tctx context.Context,\n\tobj *model.User,\n\tlast int,\n) (*model.Page, error)",
			want: generated,
		},
		"stale result": {
			prev: "(\n\tctx context.Context,\n\tobj *model.User,\n\tfirst int,\n) ([]*model.Page, error)",
			want: generated,
		},
		"different import alias": {
			prev: "(\n\tctx context.Context,\n\tobj *m.User,\n\tfirst int,\n) (*m.Page, error)",
			want: generated,
		},
		"grouped parameters": {
			prev: "(\n\tctx context.Context,\n\tobj *model.User,\n\tfirst, _ int,\n) (*model.Page, error)",
			want: generated,
		},
		"not a signature": {
			prev: "(ctx context.Context",
			want: generated,
		},
		"named results unchanged": {
			generated: "(ctx context.Context) (_ *model.Page, err error)",
			prev:      "(\n\tctx context.Context,\n) (_ *model.Page, err error)",
			want:      "(\n\tctx context.Context,\n) (_ *model.Page, err error)",
		},
		"batch unchanged": {
			generated: "(ctx context.Context, objs []*model.User) ([]string, error)",
			prev:      "(\n\tctx context.Context,\n\tobjs []*model.User,\n) ([]string, error)",
			want:      "(\n\tctx context.Context,\n\tobjs []*model.User,\n) ([]string, error)",
		},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			gen := cmp.Or(tc.generated, generated)
			require.Equal(t, tc.want, reuseSignature(tc.prev, gen))
		})
	}
}
