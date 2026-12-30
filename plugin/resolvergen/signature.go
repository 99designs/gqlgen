package resolvergen

import (
	"bytes"
	"go/format"
	"go/parser"
	"go/token"
)

// reuseSignature chooses between a resolver's previous signature text and the
// one generated from the schema, so regenerating keeps the user's line breaks
// and comments for as long as the signature itself is unchanged.
//
// Requires: generated is a signature gqlgen emits: parameters and results,
// without the leading "func". prev is the previous source text of the same
// span, or "" when there is none.
// Ensures: returns prev when it declares the same parameters and results as
// generated, ignoring layout and comments; otherwise returns generated.
func reuseSignature(prev, generated string) string {
	if prev == "" {
		return generated
	}
	expr, err := parser.ParseExpr("func" + prev)
	if err != nil {
		return generated
	}
	// Printing with an empty file set has no line information, so the printer
	// writes prev on one line, in the form gqlgen generates.
	var flat bytes.Buffer
	if err := format.Node(&flat, token.NewFileSet(), expr); err != nil ||
		flat.String() != "func"+generated {
		return generated
	}
	return prev
}
