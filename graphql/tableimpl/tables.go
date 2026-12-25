package tableimpl

import (
	"context"
	"fmt"

	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Table is a type that InitTables registers: an object, with Object set, an input, with Input
// set, or another type, whose Go type is that of Zero.
type Table[EC Context] struct {
	Object *Object[EC]
	Input  *Input[EC]
	Name   string
	Zero   any
	// Dense is set when Fields or InputFields list every field, as Object.Init takes them,
	// rather than those that need more than the schema says, as Object.InitSparse does.
	Dense bool

	// Resolve and Fields are what Object.Init takes.
	Resolve Resolve[EC]
	Fields  []Field[EC]
	// ComplexityRoot, ComplexityNames and Complexity are what Object.SetComplexity takes,
	// which is not called without a ComplexityRoot.
	ComplexityRoot  string
	ComplexityNames []ComplexityName
	Complexity      ComplexityOf[EC]

	// GoType, Pointer, IsMap and Set are those of Input, and InputFields are its fields.
	GoType      string
	Pointer     bool
	IsMap       bool
	Set         func(it any, field string, v any) error
	InputFields []InputField[EC]

	// Interface marshals the values of an interface or union.
	Interface func(ctx context.Context, ec EC, sel ast.SelectionSet, v any) graphql.Marshaler
}

// InitTables registers tables with s. Most of them are constant data, which costs the compiler
// less than a call for each. One list has the types of every kind, so that the generated code
// has one line that stays the same between two types.
//
//go:noinline
func InitTables[EC Context](s *Schema[EC], tables []Table[EC]) {
	for i := range tables {
		t := &tables[i]
		switch {
		case t.Object != nil:
			if t.Dense {
				t.Object.Init(s, t.Name, t.Resolve, t.Fields)
			} else {
				t.Object.InitSparse(s, t.Name, t.Resolve, t.Zero, t.Fields)
			}
			if t.ComplexityRoot != "" {
				t.Object.SetComplexity(t.ComplexityRoot, t.ComplexityNames, t.Complexity)
			}
		case t.Input != nil:
			t.Input.Init(s, Input[EC]{
				Name:    t.Name,
				GoType:  t.GoType,
				Zero:    t.Zero,
				Pointer: t.Pointer,
				IsMap:   t.IsMap,
				Sparse:  !t.Dense,
				Set:     t.Set,
			}, t.InputFields)
		case t.Interface != nil:
			s.RegisterInterface(t.Name, t.Zero, t.Interface)
		default:
			s.RegisterType(t.Name, t.Zero)
		}
	}
}

// UnexpectedType is the error of generated code for v, a value of another type than that of
// the field called of. Generated code calls it rather than fmt.Errorf, whose import would come
// and go with the fields that need it, and be lost when Git merges two such changes.
func UnexpectedType(v any, of string) error {
	return fmt.Errorf("unexpected type %T for %s", v, of)
}

// UnexpectedImplementor is what generated code panics with for v, a value of the interface or
// union called name whose type is not one of its objects. See UnexpectedType.
func UnexpectedImplementor(v any, name string) error {
	return fmt.Errorf(
		"unexpected type %T; non-generated variants of %s must implement graphql.Marshaler",
		v, name,
	)
}
