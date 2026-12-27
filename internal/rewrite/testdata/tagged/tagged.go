//go:build rewrite_test_tag

package tagged

type Resolver struct{}

func (Resolver) Method() string {
	return "user code"
}
