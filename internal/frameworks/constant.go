package frameworks

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Constant is a value that a table states. Its form is that of a literal, so the
// text "true" is not the value true. The zero value is no constant.
type Constant struct {
	Form string // text, number, bool, null, or name for the full name of a constant
	Text string
}

// DecodeDoc reads text, a number, true, false, {literal: "null"} or
// {name: System.StringComparison.Ordinal}.
func (c *Constant) DecodeDoc(n *docload.Node) error {
	if n.IsObject() {
		name, literal := "", ""
		if v, ok := n.Field("name"); ok {
			name, _ = v.Text()
		}
		if v, ok := n.Field("literal"); ok {
			literal, _ = v.Text()
		}
		if literal == "null" && len(n.Object) == 1 {
			c.Form = literal
			return nil
		}
		if len(n.Object) != 1 || container(name) == "" {
			return n.Errorf("expected the full name of a constant, or null as a literal")
		}
		*c = Constant{"name", name}
		return nil
	}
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
	return c == v || c.Form == "null" && v.Form == "null" || c.Form == "text" && v == Constant{"symbol", c.Text}
}

// selects reports whether a value is this constant. Two names of one type stand
// for two values. Any other name can stand for the same one.
func (c Constant) selects(v Value) answer {
	switch {
	case c.Form == "name" && v.Name == c.Text:
		return yes
	case c.Form == "name" && container(v.Name) == container(c.Text):
		return no
	case v.Made && (c.Form == "null" || c.Form == "bool"):
		return no
	case c.Form == "name" || !v.Known:
		return maybe
	case c.is(v.Constant):
		return yes
	}
	return no
}

// container is the full name without its last part.
func container(name string) string {
	return strings.TrimRight(name[:max(strings.LastIndexAny(name, `.:\`), 0)], `.:\`)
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
