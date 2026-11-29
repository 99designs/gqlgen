package tableimpl

import (
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/graphql"
)

// Scalars holds the marshalers and unmarshalers of the built-in scalars, bound to the Go
// types and the functions of the graphql package that gqlgen binds them to by default,
// which the tables of every schema would otherwise build alike. The generated code refers
// to them for the type references bound so, and builds those of the others, such as a
// String bound to other marshalers, itself.
type Scalars[EC any] struct {
	String, ID Scalar[EC, string]
	Int        Scalar[EC, int]
	Float      Scalar[EC, float64]
	Boolean    Scalar[EC, bool]
}

// Scalar holds the marshalers and unmarshalers of one built-in scalar, as the generated
// code builds them for the type references of the scalar: the values and the pointers to
// them, of the non-null type and of the nullable one.
type Scalar[EC, V any] struct {
	NonNull, Nullable       OutFor[EC, V]
	NonNullPtr, NullablePtr OutFor[EC, *V]
	// InValue unmarshals a value, InPtr a pointer of the nullable type, which null
	// unmarshals to nil, and InNonNullPtr a pointer of the non-null type.
	InValue             InFor[EC, V]
	InPtr, InNonNullPtr InFor[EC, *V]
}

// newScalars returns the Scalars that NewSchema gives a Schema.
func newScalars[EC any]() Scalars[EC] {
	return Scalars[EC]{
		String:  newScalar[EC]("String", graphql.MarshalString, graphql.UnmarshalString),
		ID:      newScalar[EC]("ID", graphql.MarshalID, graphql.UnmarshalID),
		Int:     newScalar[EC]("Int", graphql.MarshalInt, graphql.UnmarshalInt),
		Boolean: newScalar[EC]("Boolean", graphql.MarshalBoolean, graphql.UnmarshalBoolean),
		Float: Scalar[EC, float64]{
			NonNull:      OutOf(MarshalFuncContext[EC]("Float!", graphql.MarshalFloatContext)),
			Nullable:     OutOf(MarshalFuncContext[EC]("Float", graphql.MarshalFloatContext)),
			NonNullPtr:   OutOf(MarshalFuncContextPtr[EC]("Float!", graphql.MarshalFloatContext)),
			NullablePtr:  OutOf(MarshalFuncContextPtr[EC]("Float", graphql.MarshalFloatContext)),
			InValue:      InOf(UnmarshalFuncContext[EC](graphql.UnmarshalFloatContext)),
			InPtr:        InOf(UnmarshalFuncContextPtr[EC](true, graphql.UnmarshalFloatContext)),
			InNonNullPtr: InOf(UnmarshalFuncContextPtr[EC](false, graphql.UnmarshalFloatContext)),
		},
	}
}

// newScalar returns the Scalar of the built-in scalar called name, which m marshals and u
// unmarshals.
func newScalar[EC, V any](
	name string,
	m func(V) graphql.Marshaler,
	u func(any) (V, error),
) Scalar[EC, V] {
	return Scalar[EC, V]{
		NonNull:      OutOf(MarshalFunc[EC](name+"!", m)),
		Nullable:     OutOf(MarshalFunc[EC](name, m)),
		NonNullPtr:   OutOf(MarshalFuncPtr[EC](name+"!", m)),
		NullablePtr:  OutOf(MarshalFuncPtr[EC](name, m)),
		InValue:      InOf(UnmarshalFunc[EC](u)),
		InPtr:        InOf(UnmarshalFuncPtr[EC](true, u)),
		InNonNullPtr: InOf(UnmarshalFuncPtr[EC](false, u)),
	}
}

// defaultBuiltinOut returns the Out of a built-in scalar or 1D list of a built-in scalar
// bound to its default Go type (value for non-null, pointer for nullable), or nil when
// typ is not such a type.
func (s *Schema[EC]) defaultBuiltinOut(typ *ast.Type) *Out[EC] {
	if typ.Elem == nil {
		switch typ.NamedType {
		case "String":
			if typ.NonNull {
				return s.Scalars.String.NonNull.Out
			}
			return s.Scalars.String.NullablePtr.Out
		case "ID":
			if typ.NonNull {
				return s.Scalars.ID.NonNull.Out
			}
			return s.Scalars.ID.NullablePtr.Out
		case "Int":
			if typ.NonNull {
				return s.Scalars.Int.NonNull.Out
			}
			return s.Scalars.Int.NullablePtr.Out
		case "Float":
			if typ.NonNull {
				return s.Scalars.Float.NonNull.Out
			}
			return s.Scalars.Float.NullablePtr.Out
		case "Boolean":
			if typ.NonNull {
				return s.Scalars.Boolean.NonNull.Out
			}
			return s.Scalars.Boolean.NullablePtr.Out
		}
		return nil
	}
	if typ.Elem.Elem != nil {
		return nil
	}
	key := keyOf(typ, nil)
	if o := s.outs[key]; o != nil {
		return o
	}
	opts := ListOptions{Nullable: !typ.NonNull, ElemNonNull: typ.Elem.NonNull, Leaf: true}
	var o *Out[EC]
	switch typ.Elem.NamedType {
	case "String":
		if typ.Elem.NonNull {
			o = ListOut(s.Scalars.String.NonNull.Marshal, opts)
		} else {
			o = ListOut(s.Scalars.String.NullablePtr.Marshal, opts)
		}
	case "ID":
		if typ.Elem.NonNull {
			o = ListOut(s.Scalars.ID.NonNull.Marshal, opts)
		} else {
			o = ListOut(s.Scalars.ID.NullablePtr.Marshal, opts)
		}
	case "Int":
		if typ.Elem.NonNull {
			o = ListOut(s.Scalars.Int.NonNull.Marshal, opts)
		} else {
			o = ListOut(s.Scalars.Int.NullablePtr.Marshal, opts)
		}
	case "Float":
		if typ.Elem.NonNull {
			o = ListOut(s.Scalars.Float.NonNull.Marshal, opts)
		} else {
			o = ListOut(s.Scalars.Float.NullablePtr.Marshal, opts)
		}
	case "Boolean":
		if typ.Elem.NonNull {
			o = ListOut(s.Scalars.Boolean.NonNull.Marshal, opts)
		} else {
			o = ListOut(s.Scalars.Boolean.NullablePtr.Marshal, opts)
		}
	default:
		return nil
	}
	s.outs[key] = o
	return o
}

// defaultBuiltinIn returns the In of a built-in scalar or 1D list of a built-in scalar
// bound to its default Go type (value for non-null, pointer for nullable), or nil when
// typ is not such a type.
func (s *Schema[EC]) defaultBuiltinIn(typ *ast.Type) *In[EC] {
	if typ.Elem == nil {
		switch typ.NamedType {
		case "String":
			if typ.NonNull {
				return s.Scalars.String.InValue.In
			}
			return s.Scalars.String.InPtr.In
		case "ID":
			if typ.NonNull {
				return s.Scalars.ID.InValue.In
			}
			return s.Scalars.ID.InPtr.In
		case "Int":
			if typ.NonNull {
				return s.Scalars.Int.InValue.In
			}
			return s.Scalars.Int.InPtr.In
		case "Float":
			if typ.NonNull {
				return s.Scalars.Float.InValue.In
			}
			return s.Scalars.Float.InPtr.In
		case "Boolean":
			if typ.NonNull {
				return s.Scalars.Boolean.InValue.In
			}
			return s.Scalars.Boolean.InPtr.In
		}
		return nil
	}
	if typ.Elem.Elem != nil {
		return nil
	}
	key := keyOf(typ, nil)
	if in := s.ins[key]; in != nil {
		return in
	}
	nullable := !typ.NonNull
	var in *In[EC]
	switch typ.Elem.NamedType {
	case "String":
		if typ.Elem.NonNull {
			in = ListIn(nullable, s.Scalars.String.InValue.Unmarshal)
		} else {
			in = ListIn(nullable, s.Scalars.String.InPtr.Unmarshal)
		}
	case "ID":
		if typ.Elem.NonNull {
			in = ListIn(nullable, s.Scalars.ID.InValue.Unmarshal)
		} else {
			in = ListIn(nullable, s.Scalars.ID.InPtr.Unmarshal)
		}
	case "Int":
		if typ.Elem.NonNull {
			in = ListIn(nullable, s.Scalars.Int.InValue.Unmarshal)
		} else {
			in = ListIn(nullable, s.Scalars.Int.InPtr.Unmarshal)
		}
	case "Float":
		if typ.Elem.NonNull {
			in = ListIn(nullable, s.Scalars.Float.InValue.Unmarshal)
		} else {
			in = ListIn(nullable, s.Scalars.Float.InPtr.Unmarshal)
		}
	case "Boolean":
		if typ.Elem.NonNull {
			in = ListIn(nullable, s.Scalars.Boolean.InValue.Unmarshal)
		} else {
			in = ListIn(nullable, s.Scalars.Boolean.InPtr.Unmarshal)
		}
	default:
		return nil
	}
	s.ins[key] = in
	return in
}
