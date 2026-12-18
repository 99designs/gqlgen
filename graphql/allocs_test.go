package graphql

import (
	"io"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
)

// deferredGroupSink keeps the group NewDeferredGroup returns alive, so the
// compiler cannot drop an allocation the constructor makes.
var deferredGroupSink DeferredGroup

// These run once per object in a response, so an allocation added to one is
// multiplied by every object returned. A benchmark reports that but never
// fails, so a test holds the count at zero.
//
// Not parallel: testing.AllocsPerRun counts every allocation in the process,
// so a test running alongside would be counted too.
func TestPerObjectPathsDoNotAllocate(t *testing.T) {
	fields := make([]CollectedField, 4)
	for i := range fields {
		fields[i] = collectedField("field" + strconv.Itoa(i))
	}
	out := NewFieldSet(fields)
	for i := range out.Values {
		out.Values[i] = MarshalString("value")
	}
	ctx := t.Context()

	cases := map[string]func(){
		"FieldSet.MarshalGQL of a small object": func() { out.MarshalGQL(io.Discard) },
		"NewDeferredGroup":                      func() { deferredGroupSink = NewDeferredGroup(ctx) },
	}
	for name, run := range cases {
		t.Run(name, func(t *testing.T) {
			assert.Zero(t, testing.AllocsPerRun(100, run))
		})
	}
}
