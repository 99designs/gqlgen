package codegen

import (
	"github.com/vektah/gqlparser/v2/ast"

	"github.com/99designs/gqlgen/codegen/config"
)

// ListMarshalFunc returns the name of the graphql package function that the
// generated marshaler for a list of elem calls to marshal the elements.
//
// It returns "MarshalSlice" only when exec.sequential_list_marshaling is enabled
// and the element marshaler cannot block. Otherwise it returns
// "MarshalSliceConcurrently", which is the behavior before the option existed.
func (d *Data) ListMarshalFunc(elem *config.TypeReference) string {
	if d.Config.Exec.SequentialListMarshaling && !d.MarshalElementCanBlock(elem) {
		return "MarshalSlice"
	}
	return "MarshalSliceConcurrently"
}

// marshalCanBlockTypes returns the set of GraphQL type names whose marshaler can
// block — dispatch a goroutine and wait for it — computing it on first use.
//
// A type's marshaler blocks if the object dispatches at least one concurrent
// field (a resolver or context-method), has a field with a runtime directive
// (directive implementations are user code and may do I/O), has a field whose
// arguments run a directive or input coercion that can block, or has an inline
// field whose type transitively blocks (resolving that field marshals the
// field's type inline). If the schema declares a runtime FIELD directive, every
// object blocks, because a query can apply it to any field.
// An interface or union blocks if any implementor blocks. Every analysed object,
// interface and union has an entry (true or false), so MarshalElementCanBlock can
// tell an analysed non-blocking type from one the analysis never saw.
//
// This analysis identifies generated resolver concurrency, not arbitrary user
// code in field middleware, methods, or custom marshalers. Sequential
// marshaling is opt-in because that code may depend on concurrent elements.
func (d *Data) marshalCanBlockTypes() map[string]bool {
	if d.allMarshalCanBlock != nil {
		return d.allMarshalCanBlock
	}
	if d.cachedMarshalCanBlock != nil {
		return d.cachedMarshalCanBlock
	}

	blocks := make(map[string]bool, len(d.Objects)+len(d.Interfaces))
	for name := range d.Interfaces {
		blocks[name] = false
	}

	// A runtime FIELD directive can be applied to any field in a query, and
	// _fieldMiddleware runs it on plain fields too, so no object is safe.
	queryFieldDirectives := d.hasRuntimeQueryFieldDirectives()

	// Seed: an object blocks if it dispatches at least one concurrent field or
	// runs user code while resolving a field: a directive on the field or on an
	// argument, or input coercion that runs directives or input resolvers.
	inputBlocks := d.inputCanBlockTypes()
	for _, obj := range d.Objects {
		blocks[obj.Name] = queryFieldDirectives
		for _, f := range obj.Fields {
			if f.IsConcurrent() || f.HasDirectives() || d.argsCanBlock(f.Args, inputBlocks) {
				blocks[obj.Name] = true
				break
			}
		}
	}

	// Propagate along inline-field and implementor edges until stable. Only inline
	// fields matter here; a concurrent field already made its object block above.
	for changed := true; changed; {
		changed = false
		for _, obj := range d.Objects {
			if blocks[obj.Name] {
				continue
			}
			for _, f := range obj.Fields {
				if f.IsConcurrent() {
					continue
				}
				if f.TypeReference == nil || f.TypeReference.Definition == nil {
					blocks[obj.Name] = true
					changed = true
					break
				}
				def := f.TypeReference.Definition
				canBlock, known := blocks[def.Name]
				if canBlock || (!known && def.Kind != ast.Scalar && def.Kind != ast.Enum) {
					blocks[obj.Name] = true
					changed = true
					break
				}
			}
		}
		for name, iface := range d.Interfaces {
			if blocks[name] {
				continue
			}
			for _, impl := range iface.Implementors {
				canBlock, known := blocks[impl.Name]
				if !known || canBlock {
					blocks[name] = true
					changed = true
					break
				}
			}
		}
	}

	d.cachedMarshalCanBlock = blocks
	return blocks
}

// hasRuntimeQueryFieldDirectives reports whether the schema declares a FIELD
// directive that runs at request time. Built-in directives such as @skip and
// @include are SkipRuntime and do not count.
func (d *Data) hasRuntimeQueryFieldDirectives() bool {
	for _, dir := range d.AllDirectives.LocationDirectives(string(ast.LocationField)) {
		if !dir.SkipRuntime {
			return true
		}
	}
	return false
}

// argsCanBlock reports whether coercing the arguments runs user code: a runtime
// argument directive, or an input object whose coercion can block.
func (d *Data) argsCanBlock(args []*FieldArgument, inputBlocks map[string]bool) bool {
	for _, arg := range args {
		if len(arg.ImplDirectives()) > 0 || inputRefCanBlock(arg.TypeReference, inputBlocks) {
			return true
		}
	}
	return false
}

// inputRefCanBlock reports whether unmarshaling a value of the given type can
// block. ref.Definition follows through list wrappers. An input object missing
// from inputBlocks is treated as blocking.
func inputRefCanBlock(ref *config.TypeReference, inputBlocks map[string]bool) bool {
	if ref == nil || ref.Definition == nil || ref.Definition.Kind != ast.InputObject {
		return false
	}
	blocks, known := inputBlocks[ref.Definition.Name]
	return blocks || !known
}

// inputCanBlockTypes returns, for each input object, whether unmarshaling it runs
// user code: an INPUT_OBJECT or input field directive, or an input field
// resolver, directly or through a nested input field.
func (d *Data) inputCanBlockTypes() map[string]bool {
	blocks := make(map[string]bool, len(d.Inputs))
	for _, input := range d.Inputs {
		blocks[input.Name] = len(input.InputObjectDirectives()) > 0
		for _, f := range input.Fields {
			if f.IsResolver || f.HasDirectives() {
				blocks[input.Name] = true
				break
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for _, input := range d.Inputs {
			if blocks[input.Name] {
				continue
			}
			for _, f := range input.Fields {
				if inputRefCanBlock(f.TypeReference, blocks) {
					blocks[input.Name] = true
					changed = true
					break
				}
			}
		}
	}
	return blocks
}

// MarshalElementCanBlock reports whether the generated marshaler dispatches
// concurrent fields. elem.Definition follows through list wrappers, so the
// innermost named type decides it for lists of lists. Unknown object types are
// treated conservatively as blocking.
func (d *Data) MarshalElementCanBlock(elem *config.TypeReference) bool {
	if elem == nil || elem.Definition == nil {
		return true
	}
	switch elem.Definition.Kind {
	case ast.Scalar, ast.Enum:
		return false
	}
	blocks, known := d.marshalCanBlockTypes()[elem.Definition.Name]
	if !known {
		return true
	}
	return blocks
}
