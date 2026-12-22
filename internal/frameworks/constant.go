package frameworks

import (
	"fmt"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Constant is a value that a table states. Its form is that of a literal, so the
// text "true" is not the value true. The zero value is no constant.
type Constant struct {
	Form string // text, number or bool
	Text string
}

// DecodeDoc reads text, a number, true or false.
func (c *Constant) DecodeDoc(n *docload.Node) error {
	switch n.Scalar.(type) {
	case string:
		c.Form = "text"
	case int:
		c.Form = "number"
	case bool:
		c.Form = "bool"
	default:
		return n.Errorf("expected a constant")
	}
	c.Text = fmt.Sprint(n.Scalar)
	return nil
}

// is reports whether a value in the source is this constant. A table writes a
// symbol as text.
func (c Constant) is(v Constant) bool {
	return c == v || c.Form == "text" && v == Constant{"symbol", c.Text}
}

// number reads a text as the number that it spells, since a document holds no
// fractions.
func (c *Constant) number() bool {
	if _, err := strconv.ParseFloat(c.Text, 64); err != nil || c.Form == "bool" {
		return false
	}
	c.Form = "number"
	return true
}
