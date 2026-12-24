package customresolver

import "context"

type Resolver struct{}

type Input struct{}

type QueryResolver interface {
	Resolver(ctx context.Context, input *Input) (*Resolver, error)
	Kept(ctx context.Context) (int, error)
	Moved(ctx context.Context) (string, error)
	Added(ctx context.Context) (string, error)
}

type ResolverResolver interface {
	Name(ctx context.Context, obj *Resolver) (string, error)
	BatchName(ctx context.Context, objs []*Resolver) ([]string, error)
}

type InputResolver interface {
	Name(ctx context.Context, obj *Input, data string) error
}
