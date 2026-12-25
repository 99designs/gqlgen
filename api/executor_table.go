//go:build gqlgen_table

package api

import (
	"github.com/99designs/gqlgen/codegen"
	"github.com/99designs/gqlgen/internal/tablecodegen"
)

const tableEnabled = true

// prepareTableExecutor builds the data of table mode from data, before the plugins generate
// their code, so that it can tell what they changed.
func prepareTableExecutor(data *codegen.Data) (*executor, error) {
	tableData, err := tablecodegen.Build(data)
	if err != nil {
		return nil, err
	}
	return &executor{
		resolverInterfaces: func() error {
			return tablecodegen.GenerateResolverInterfaces(tableData)
		},
		code: func(incrementalOpts *codegen.IncrementalOptions) error {
			if incrementalOpts != nil {
				return tablecodegen.GenerateCodeIncremental(tableData, *incrementalOpts)
			}
			return tablecodegen.GenerateCode(tableData)
		},
	}, nil
}
