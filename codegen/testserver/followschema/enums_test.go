package followschema

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/99designs/gqlgen/client"
	"github.com/99designs/gqlgen/graphql/handler"
	"github.com/99designs/gqlgen/graphql/handler/transport"
)

func TestEnumsResolver(t *testing.T) {
	resolvers := &Stub{}
	resolvers.QueryResolver.EnumInInput = func(ctx context.Context, input *InputWithEnumValue) (EnumTest, error) {
		return input.Enum, nil
	}

	srv := handler.New(NewExecutableSchema(Config{Resolvers: resolvers}))
	srv.AddTransport(transport.POST{})
	c := client.New(srv)

	t.Run("input with valid enum value", func(t *testing.T) {
		var resp struct {
			EnumInInput EnumTest
		}
		c.MustPost(`query {
			enumInInput(input: {enum: OK})
		}
		`, &resp)
		require.Equal(t, EnumTestOk, resp.EnumInInput)
	})

	t.Run("input with invalid enum value", func(t *testing.T) {
		var resp struct {
			EnumInInput EnumTest
		}
		err := c.Post(`query {
			enumInInput(input: {enum: INVALID})
		}
		`, &resp)
		require.EqualError(
			t,
			err,
			`http 422: {"errors":[{"message":"Value \"INVALID\" does not exist in \"EnumTest\" enum.","locations":[{"line":2,"column":30}],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
		)
	})

	t.Run("input with invalid enum value via vars", func(t *testing.T) {
		var resp struct {
			EnumInInput EnumTest
		}
		err := c.Post(`query ($input: InputWithEnumValue) {
			enumInInput(input: $input)
		}
		`, &resp, client.Var("input", map[string]any{"enum": "INVALID"}))
		require.EqualError(
			t,
			err,
			`http 422: {"errors":[{"message":"INVALID is not a valid EnumTest","path":["variable","input","enum"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
		)
	})

	// Enum variables must match schema case during variable validation (HTTP 422),
	// rather than passing validation and failing later in UnmarshalGQL (HTTP 200).
	t.Run("enum variable case sensitivity", func(t *testing.T) {
		const (
			directVarQuery = `query ($enum: EnumTest!) {
				enumInInput(input: {enum: $enum})
			}`
			inputVarQuery = `query ($input: InputWithEnumValue) {
				enumInInput(input: $input)
			}`
		)

		tests := []struct {
			name    string
			query   string
			opt     client.Option
			want    EnumTest
			wantErr string
		}{
			{
				name:  "valid uppercase enum variable",
				query: directVarQuery,
				opt:   client.Var("enum", "OK"),
				want:  EnumTestOk,
			},
			{
				name:    "lowercase enum variable",
				query:   directVarQuery,
				opt:     client.Var("enum", "ok"),
				wantErr: `http 422: {"errors":[{"message":"ok is not a valid EnumTest","path":["variable","enum"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
			{
				name:    "mixed-case enum variable",
				query:   directVarQuery,
				opt:     client.Var("enum", "Ok"),
				wantErr: `http 422: {"errors":[{"message":"Ok is not a valid EnumTest","path":["variable","enum"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
			{
				name:  "valid uppercase enum in input object variable",
				query: inputVarQuery,
				opt:   client.Var("input", map[string]any{"enum": "OK"}),
				want:  EnumTestOk,
			},
			{
				name:    "lowercase enum in input object variable",
				query:   inputVarQuery,
				opt:     client.Var("input", map[string]any{"enum": "ok"}),
				wantErr: `http 422: {"errors":[{"message":"ok is not a valid EnumTest","path":["variable","input","enum"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
			{
				name:    "mixed-case enum in input object variable",
				query:   inputVarQuery,
				opt:     client.Var("input", map[string]any{"enum": "Ok"}),
				wantErr: `http 422: {"errors":[{"message":"Ok is not a valid EnumTest","path":["variable","input","enum"],"extensions":{"code":"GRAPHQL_VALIDATION_FAILED"}}],"data":null}`,
			},
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var resp struct {
					EnumInInput EnumTest
				}
				err := c.Post(tt.query, &resp, tt.opt)
				if tt.wantErr != "" {
					require.EqualError(t, err, tt.wantErr)
					return
				}
				require.NoError(t, err)
				require.Equal(t, tt.want, resp.EnumInInput)
			})
		}
	})
}
