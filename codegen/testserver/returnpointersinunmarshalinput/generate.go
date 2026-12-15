// The directives live here because go generate skips the files of an external _test
// package, and generated_test.go is one.

//go:generate rm -f resolver.go
//go:generate go run ../../../testdata/gqlgen.go -config gqlgen.yml -stub stub.go

// Package returnpointersinunmarshalinput exists to exercise
// return_pointers_in_unmarshalinput, which inverts the generated unmarshalers to return
// a pointer. Before the nil-object early return in input.gotpl was fixed, the option
// produced a value where a pointer was declared and no schema using it compiled at all,
// so the option being generated and this package building is itself the regression test.
package returnpointersinunmarshalinput
