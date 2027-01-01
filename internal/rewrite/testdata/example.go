package testdata

import (
	lol "bytes"
	"fmt"
)

type Foo struct {
	Field int
}

func (m *Foo) Method(arg int) {
	// leading comment

	// field comment
	m.Field++

	// trailing comment
}

func (m *Foo) Multiline(
	arg int, // the argument
) (
	n int,
	err error,
) {
	return arg, nil
}

func (m *Foo) String() string {
	var buf lol.Buffer
	buf.WriteString(fmt.Sprintf("%d", m.Field))
	return buf.String()
}

func (m *Foo) Renamed() string {
	write := func(b *lol.Buffer) { b.WriteString(fmt.Sprint(m.Field)) }
	var buf lol.Buffer
	write(&buf)
	lol := struct{ Buffer int }{1}
	return buf.String() + fmt.Sprint(lol.Buffer)
}
