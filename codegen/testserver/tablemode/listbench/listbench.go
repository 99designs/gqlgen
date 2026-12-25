// Package listbench implements the listbench schema of the tablemode test server once for
// both generated packages, whose resolver interfaces have the same methods. The resolvers
// return products made in advance, so that a benchmark measures the executor alone.
package listbench

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/99designs/gqlgen/codegen/testserver/tablemode/listbench/model"
	"github.com/99designs/gqlgen/graphql"
)

// products holds 100 products with 10 variants each.
var products = func() []*model.Product {
	res := make([]*model.Product, 100)
	for i := range res {
		d := &model.ProductData{
			Title:       fmt.Sprintf("Product %d", i),
			Description: "A product of the benchmark.",
			Vendor:      "Acme",
			Tags:        []string{"new", "sale"},
			Variants:    make([]*model.Variant, 10),
		}
		for j := range d.Variants {
			d.Variants[j] = &model.Variant{
				ID:     fmt.Sprintf("p%d-v%d", i, j),
				SKU:    fmt.Sprintf("SKU-%d-%d", i, j),
				Index:  j,
				Price:  model.Money{Amount: 100*i + j, CurrencyCode: model.CurrencyCodeJPY},
				Status: model.StatusActive,
				Data: &model.VariantData{
					Title:   fmt.Sprintf("Variant %d", j),
					Barcode: fmt.Sprintf("49%011d", 100*i+j),
					Stock:   j,
				},
			}
		}
		res[i] = &model.Product{
			ID:        fmt.Sprintf("p%d", i),
			Code:      fmt.Sprintf("CODE-%d", i),
			CreatedAt: "2026-01-01T00:00:00Z",
			UpdatedAt: "2026-01-02T00:00:00Z",
			Status:    model.StatusActive,
			Data:      d,
		}
	}
	return res
}()

type Query struct{}

// Products returns the first products.
func (Query) Products(ctx context.Context, first int) (*model.ProductConnection, error) {
	nodes := products[:min(first, len(products))]
	return &model.ProductConnection{
		Nodes: nodes,
		PageInfo: &model.PageInfo{
			HasNextPage: len(nodes) < len(products),
			EndCursor:   nodes[len(nodes)-1].ID,
		},
	}, nil
}

type Product struct{}

func (Product) Title(ctx context.Context, obj *model.Product) (string, error) {
	return obj.Data.Title, nil
}

func (Product) Description(ctx context.Context, obj *model.Product) (string, error) {
	return obj.Data.Description, nil
}

func (Product) Vendor(ctx context.Context, obj *model.Product) (string, error) {
	return obj.Data.Vendor, nil
}

func (Product) Tags(ctx context.Context, obj *model.Product) ([]string, error) {
	return obj.Data.Tags, nil
}

func (Product) TotalVariants(ctx context.Context, obj *model.Product) (int, error) {
	return len(obj.Data.Variants), nil
}

// Variants returns the first variants of obj.
func (Product) Variants(
	ctx context.Context,
	obj *model.Product,
	first int,
) (*model.VariantConnection, error) {
	nodes := obj.Data.Variants[:min(first, len(obj.Data.Variants))]
	return &model.VariantConnection{
		Nodes: nodes,
		PageInfo: &model.PageInfo{
			HasNextPage: len(nodes) < len(obj.Data.Variants),
			EndCursor:   nodes[len(nodes)-1].ID,
		},
	}, nil
}

type Variant struct{}

func (Variant) Title(ctx context.Context, obj *model.Variant) (string, error) {
	return obj.Data.Title, nil
}

func (Variant) Barcode(ctx context.Context, obj *model.Variant) (string, error) {
	return obj.Data.Barcode, nil
}

func (Variant) Stock(ctx context.Context, obj *model.Variant) (int, error) {
	return obj.Data.Stock, nil
}

var errForbidden = errors.New("forbidden")

// HasRole resolves the field when roles has ADMIN, the role that the benchmark acts in.
func HasRole(ctx context.Context, obj any, next graphql.Resolver, roles []string) (any, error) {
	if !slices.Contains(roles, "ADMIN") {
		return nil, errForbidden
	}
	return next(ctx)
}
