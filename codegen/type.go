package codegen

import (
	"fmt"

	"github.com/99designs/gqlgen/codegen/config"
	"github.com/99designs/gqlgen/internal/code"
)

func (b *builder) buildTypes() (map[string]*config.TypeReference, error) {
	ret := map[string]*config.TypeReference{}
	for _, ref := range b.Binder.References {
		if err := processType(ret, ref); err != nil {
			return nil, err
		}
	}
	return ret, nil
}

// processType adds ref, and the element references it wraps, to ret under
// their uniqueness keys. References with one key share generated marshalers,
// so they must have the same GraphQL type and the same Go type by
// code.TypeKey; such references, like a type alias and its target, are
// resolved last-wins. Any other overlap would generate code that does not
// compile, or that silently marshals with the wrong function.
func processType(ret map[string]*config.TypeReference, ref *config.TypeReference) error {
	key := ref.UniquenessKey()
	if existing, found := ret[key]; found {
		// Simplistic check of content which is obviously different.
		existingGQL := fmt.Sprintf("%v", existing.GQL)
		newGQL := fmt.Sprintf("%v", ref.GQL)
		if existingGQL != newGQL {
			return fmt.Errorf(
				"non-unique key %q, trying to replace %s with %s",
				key,
				existingGQL,
				newGQL,
			)
		}

		existingGO := code.TypeKey(existing.GO)
		newGO := code.TypeKey(ref.GO)
		if existingGO != newGO {
			return fmt.Errorf(
				"%s is bound to Go types %s and %s, which would share the generated functions for %q; please report this gqlgen bug",
				newGQL,
				existingGO,
				newGO,
				key,
			)
		}
	}
	ret[key] = ref

	if ref.IsSlice() || ref.IsPtrToSlice() || ref.IsPtrToPtr() || ref.IsPtrToIntf() {
		return processType(ret, ref.Elem())
	}
	return nil
}
