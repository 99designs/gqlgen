// Package model holds the Go types of the listbench schema of the tablemode test server,
// which both generated packages bind. The fields that the schema resolves with resolvers
// are read from Data, as a resolver would load them.
package model

import (
	"fmt"
	"io"
	"strconv"
)

// Status is an enum bound to a named string type.
type Status string

const (
	StatusActive Status = "ACTIVE"
	StatusDraft  Status = "DRAFT"
)

func (s *Status) UnmarshalGQL(v any) error {
	str, ok := v.(string)
	if !ok || (str != string(StatusActive) && str != string(StatusDraft)) {
		return fmt.Errorf("%v is not a valid Status", v)
	}
	*s = Status(str)
	return nil
}

func (s Status) MarshalGQL(w io.Writer) {
	_, _ = io.WriteString(w, strconv.Quote(string(s)))
}

// CurrencyCode is an enum bound to a named string type.
type CurrencyCode string

const (
	CurrencyCodeJPY CurrencyCode = "JPY"
	CurrencyCodeUSD CurrencyCode = "USD"
)

func (c *CurrencyCode) UnmarshalGQL(v any) error {
	str, ok := v.(string)
	if !ok || (str != string(CurrencyCodeJPY) && str != string(CurrencyCodeUSD)) {
		return fmt.Errorf("%v is not a valid CurrencyCode", v)
	}
	*c = CurrencyCode(str)
	return nil
}

func (c CurrencyCode) MarshalGQL(w io.Writer) {
	_, _ = io.WriteString(w, strconv.Quote(string(c)))
}

type Money struct {
	Amount       int
	CurrencyCode CurrencyCode
}

type PageInfo struct {
	HasNextPage bool
	EndCursor   string
}

type ProductConnection struct {
	Nodes    []*Product
	PageInfo *PageInfo
}

type Product struct {
	ID        string
	Code      string
	CreatedAt string
	UpdatedAt string
	Status    Status
	Data      *ProductData
}

// ProductData holds the fields of a product that the schema resolves with resolvers.
type ProductData struct {
	Title       string
	Description string
	Vendor      string
	Tags        []string
	Variants    []*Variant
}

type VariantConnection struct {
	Nodes    []*Variant
	PageInfo *PageInfo
}

type Variant struct {
	ID     string
	SKU    string
	Index  int
	Price  Money
	Status Status
	Data   *VariantData
}

// VariantData holds the fields of a variant that the schema resolves with resolvers.
type VariantData struct {
	Title   string
	Barcode string
	Stock   int
}
