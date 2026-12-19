//go:build !gqlgen_table

package api

import (
	"github.com/99designs/gqlgen/codegen"
)

const tableEnabled = false

func prepareTableExecutor(*codegen.Data) (func(*codegen.IncrementalOptions) error, error) {
	return nil, errTableDisabled
}
