package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSchemaDirectory(t *testing.T) {
	tests := map[string]struct {
		patterns []string
		source   string
		want     string
	}{
		"below a recursive pattern": {
			[]string{"graph/schema/**/*.graphqls"},
			"graph/schema/user/a.graphqls",
			"user",
		},
		"below a directory pattern": {
			[]string{"graph/schema/*/*.graphqls"},
			"graph/schema/user/a.graphqls",
			"user",
		},
		"nested directories": {
			[]string{"graph/schema/**/*.graphqls"},
			"graph/schema/user/admin/a.graphqls",
			"user",
		},
		"in the schema root": {
			[]string{"graph/schema/**/*.graphqls"},
			"graph/schema/a.graphqls",
			"",
		},
		"root and directory patterns": {
			[]string{"graph/*.graphqls", "graph/user/*.graphqls"},
			"graph/user/a.graphqls",
			"user",
		},
		"one pattern per directory": {
			[]string{"graph/todo/*.graphqls", "graph/user/*.graphqls"},
			"graph/user/a.graphqls",
			"user",
		},
		"common prefix of two names": {
			[]string{"graph/user/*.graphqls", "graph/users/*.graphqls"},
			"graph/users/a.graphqls",
			"users",
		},
		"single directory is the root": {
			[]string{"graph/user/*.graphqls"},
			"graph/user/a.graphqls",
			"",
		},
		"root is the working directory": {
			[]string{"*.graphqls", "user/*.graphqls"}, "user/a.graphqls", "user",
		},
		"dot slash": {
			[]string{"./graph/a.graphqls", "./graph/user/a.graphqls"},
			"./graph/user/a.graphqls",
			"user",
		},
		"absolute": {
			[]string{"/graph/**/*.graphqls"},
			"/graph/user/a.graphqls",
			"user",
		},
		"absolute with only the file system root in common": {
			[]string{"/graph/*.graphqls", "/shared/*.graphqls"},
			"/shared/a.graphqls",
			"shared",
		},
		"nothing in common": {
			[]string{"todo/*.graphqls", "user/*.graphqls"},
			"user/a.graphqls",
			"user",
		},
		"outside the working directory": {
			[]string{"*.graphqls", "../shared/*.graphqls"},
			"../shared/a.graphqls",
			"",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			cfg := &Config{
				SchemaFilename: StringList{tt.source},
				schemaRoot:     schemaRoot(tt.patterns),
			}
			require.Equal(t, tt.want, cfg.SchemaDirectory(tt.source))
		})
	}

	t.Run("source of a plugin", func(t *testing.T) {
		cfg := &Config{SchemaFilename: StringList{"schema.graphqls"}, schemaRoot: "."}
		require.Empty(t, cfg.SchemaDirectory("federation/entity.graphql"))
	})
}

func TestPackagePerDirectoryCheck(t *testing.T) {
	tests := map[string]struct {
		resolver ResolverConfig
		model    PackageConfig
		wantErr  string
	}{
		"valid": {
			resolver: ResolverConfig{Layout: LayoutFollowSchema, DirName: "graph"},
			model:    PackageConfig{Filename: "graph/model/models_gen.go"},
		},
		"single file layout": {
			resolver: ResolverConfig{Layout: LayoutSingleFile, Filename: "graph/resolver.go"},
			wantErr:  "layout=follow-schema",
		},
		"custom template": {
			resolver: ResolverConfig{
				Layout:           LayoutFollowSchema,
				DirName:          "graph",
				ResolverTemplate: "a.gotpl",
			},
			wantErr: "resolver_template",
		},
		"preserved resolvers": {
			resolver: ResolverConfig{
				Layout:           LayoutFollowSchema,
				DirName:          "graph",
				PreserveResolver: true,
			},
			wantErr: "preserve_resolver",
		},
		"unexported resolver type": {
			resolver: ResolverConfig{
				Layout:  LayoutFollowSchema,
				DirName: "graph",
				Type:    "resolver",
			},
			wantErr: "exported resolver type",
		},
		"models in the resolver package": {
			resolver: ResolverConfig{Layout: LayoutFollowSchema, DirName: "graph"},
			model:    PackageConfig{Filename: "graph/models_gen.go"},
			wantErr:  "models in a different package",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			tt.resolver.PackagePerDirectory = true
			cfg := &Config{
				Exec:     ExecConfig{Filename: "generated/generated.go"},
				Model:    tt.model,
				Resolver: tt.resolver,
			}
			err := cfg.check()
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
