package generated

import (
	"context"
	"encoding/json"
	f "fmt"
)

// PopulateMultiHelloMultipleRequiresRequires is the requires populator for the MultiHelloMultipleRequires entity.
func (ec *executionContext) PopulateMultiHelloMultipleRequiresRequires(ctx context.Context, entity *MultiHelloMultipleRequires, reps map[string]any) error {
	entity.Name, _ = reps["name"].(string)
	entity.Key1, _ = reps["key1"].(string)
	entity.Key2, _ = reps["key2"].(string)

	return nil
}

// PopulateMultiHelloRequiresRequires is the requires populator for the MultiHelloRequires entity.
func (ec *executionContext) PopulateMultiHelloRequiresRequires(ctx context.Context, entity *MultiHelloRequires, reps map[string]any) error {
	entity.Name, _ = reps["name"].(string)
	entity.Key1, _ = reps["key1"].(string)

	return nil
}

// PopulateMultiPlanetRequiresNestedRequires is the requires populator for the MultiPlanetRequiresNested entity.
func (ec *executionContext) PopulateMultiPlanetRequiresNestedRequires(ctx context.Context, entity *MultiPlanetRequiresNested, reps map[string]any) error {
	entity.Name = reps["name"].(string)
	entity.World = &World{
		Foo: reps["world"].(map[string]any)["foo"].(string),
	}
	return nil
}

// PopulatePersonRequires is the requires populator for the Person entity.
func (ec *executionContext) PopulatePersonRequires(ctx context.Context, entity *Person, reps map[string]any) error {
	gender, _ := reps["gender"].(map[string]any)
	description, _ := gender["description"].(string)
	switch gender["__typename"] {
	case "Male":
		entity.Gender = Male{Description: description}
	case "Female":
		entity.Gender = Female{Description: description}
	default:
		return f.Errorf("unknown Gender member %v", gender["__typename"])
	}
	pet, _ := reps["pet"].(map[string]any)
	name, _ := pet["name"].(string)
	entity.Pet = Dog{Name: name}
	message := f.Sprintf("%s (%s) with %s", gender["__typename"], description, name)
	entity.WelcomeMessage = &message
	return nil
}

// PopulatePlanetMultipleRequiresRequires is the requires populator for the PlanetMultipleRequires entity.
func (ec *executionContext) PopulatePlanetMultipleRequiresRequires(ctx context.Context, entity *PlanetMultipleRequires, reps map[string]any) error {
	diameter, _ := reps["diameter"].(json.Number).Int64()
	density, _ := reps["density"].(json.Number).Int64()
	entity.Name = reps["name"].(string)
	entity.Diameter = int(diameter)
	entity.Density = int(density)
	return nil
}

// PopulatePlanetRequiresNestedRequires is the requires populator for the PlanetRequiresNested entity.
func (ec *executionContext) PopulatePlanetRequiresNestedRequires(ctx context.Context, entity *PlanetRequiresNested, reps map[string]any) error {
	entity.Name = reps["name"].(string)
	entity.World = &World{
		Foo: reps["world"].(map[string]any)["foo"].(string),
	}
	return nil
}

// PopulatePlanetRequiresRequires is the requires populator for the PlanetRequires entity.
func (ec *executionContext) PopulatePlanetRequiresRequires(ctx context.Context, entity *PlanetRequires, reps map[string]any) error {
	diameter, _ := reps["diameter"].(json.Number).Int64()
	entity.Name = reps["name"].(string)
	entity.Diameter = int(diameter)
	return nil
}
