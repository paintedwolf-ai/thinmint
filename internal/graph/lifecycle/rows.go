package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const maxRows = 256

// addRows reads every source of rows of a test. If one cannot be read the
// inputs are unknown, and the test has no rows but a gap.
func (e *reader) addRows(t *Test, f *found) {
	var listed []Row
	var products [][]Row
	var made []syntax.Node
	seenGenerated := false
	for _, loop := range f.loops {
		rows, ok := e.loopRows(loop)
		if !ok {
			f.unreadRows(t, loop, true)
			return
		}
		products = append(products, rows)
	}
	for _, r := range f.sources() {
		if r.row == nil || r.row.Rows == nil && !r.unknownField("rows") {
			continue
		}
		if r.row.Rows != nil && r.row.Rows.Source == "generated" {
			if seenGenerated {
				f.unreadRows(t, r.at, false)
				return
			}
			got, ok := generatedRows(e, r)
			if !ok {
				f.unreadRows(t, r.at, false)
				return
			}
			seenGenerated = true
			made = append(made, got...)
			continue
		}
		rows, ok := e.sourceRows(r.role, r.params, f)
		if !ok {
			f.unreadRows(t, r.at, false) // a row can have marks
			return
		}
		if r.row.Rows.Source == "product" {
			products = append(products, rows)
		} else {
			listed = append(listed, rows...)
		}
	}
	if listed != nil {
		products = append(products, listed)
	}
	rows, ok := product(products)
	if !ok {
		f.unreadRows(t, f.decl, len(products) == len(f.loops))
		return
	}
	if len(made) > 0 && len(rows) > 0 {
		for _, p := range rowTargets(rows) {
			if slices.Contains(made, p) {
				f.unreadRows(t, f.decl, false)
				return
			}
		}
	}
	f.made = made
	t.Rows = rows
}

// sourced is a role that can supply rows, with the parameters they fill.
type sourced struct {
	role
	params []syntax.Node
	around bool // it stands on a class or suite around the test
}

// sources lists the roles that can supply rows, those of the scopes first. The
// rows of a class reach its tests, and those of a called suite its own body.
func (f *found) sources() []sourced {
	var out []sourced
	own := f.body.parameters()
	for _, s := range f.scope.chain() {
		params := own
		if s.kind == inSuite {
			params = s.body.parameters()
		}
		for _, c := range s.family() {
			for _, r := range c.rows {
				out = append(out, sourced{r, params, true})
			}
		}
	}
	for _, r := range append([]role{f.role}, f.others...) {
		out = append(out, sourced{r, own, false})
	}
	return out
}

func (f *found) unreadRows(t *Test, at syntax.Node, values bool) {
	f.noRows = true
	t.Gaps = append(t.Gaps, Gap{At: at, Reason: "the rows of the test are not known", Rows: true, Values: values})
}

// product combines each row of one source with each row of the next.
func product(sources [][]Row) ([]Row, bool) {
	if len(sources) == 0 {
		return nil, true
	}
	out := sources[0]
	for _, rows := range sources[1:] {
		if len(out)*len(rows) > maxRows {
			return nil, false
		}
		var next []Row
		for _, a := range out {
			for _, b := range rows {
				next = append(next, Row{At: b.At, Cells: slices.Concat(a.Cells, b.Cells)})
			}
		}
		out = next
	}
	return out, len(out) <= maxRows
}

func rowTargets(rows []Row) []syntax.Node {
	var out []syntax.Node
	for _, r := range rows {
		for _, c := range r.Cells {
			if !slices.Contains(out, c.Target) {
				out = append(out, c.Target)
			}
		}
	}
	return out
}

// loopRows gives the loop variable each element of a list that is written out.
func (e *reader) loopRows(loop syntax.Node) ([]Row, bool) {
	over, target := loop.One(syntax.PartOver), loop.One(syntax.PartTarget)
	if loop.Kind() == syntax.Call {
		over, target = eachOf(loop)
	}
	if !over.Valid() || !target.Valid() {
		return nil, false
	}
	items, ok := e.elements(over)
	var out []Row
	for _, item := range items {
		out = append(out, Row{At: item, Cells: []Cell{{Target: target, Value: item}}})
	}
	return out, ok
}

// eachOf splits a call that runs a function for each element of its receiver.
func eachOf(call syntax.Node) (over, target syntax.Node) {
	over = call.One(syntax.PartCallee).One(syntax.PartObject)
	callbacks := call.All(syntax.PartArguments)
	if block := call.One(syntax.PartBlock); block.Valid() {
		callbacks = append(callbacks, block)
	}
	for _, n := range callbacks {
		if n.Kind() == syntax.Argument {
			n = n.One(syntax.PartValue)
		}
		if params := callableOf(n).parameters(); len(params) == 1 {
			target = params[0]
		}
	}
	return over, target
}

// sourceRows reads the rows that one annotation or link supplies.
func (e *reader) sourceRows(r role, params []syntax.Node, f *found) ([]Row, bool) {
	from := r.row.Rows
	if from == nil || r.unknownField("rows") {
		return nil, false
	}
	switch from.Source {
	case "values", "product":
		if len(from.At) == 1 && from.At[0].From == "rest" {
			return e.restRows(r, params)
		}
		if at, _ := e.first(r.at, r.row.Takes, from.At); at.Valid() {
			if items, ok := e.elements(at); ok {
				return e.eachRow(items, r, params)
			}
		}
	case "text":
		return e.textRows(r, params)
	case "member":
		return e.memberRows(r, params, f)
	}
	return nil, false
}

// generatedRows lists the parameters that the framework fills with values it makes.
// Unmodeled binding shapes (such as right-aligned positional strategies, mixed
// positional/keyword calls, defaulted/variadic parameters, or incompatible
// positional-only/keyword-only separators) conservatively return false so rows
// remain unknown.
func generatedRows(e *reader, r sourced) ([]syntax.Node, bool) {
	if r.around || r.unknownField("rows") || r.row.Rows.Source != "generated" || len(r.row.Rows.At) != 1 {
		return nil, false
	}
	values, ok := e.rest(r.at, r.row.Takes, r.row.Rows.At[0])
	if !ok || len(values) == 0 || slices.ContainsFunc(r.params, func(p syntax.Node) bool { return p.One(syntax.PartDefault).Valid() }) {
		return nil, false
	}
	varies := func(p syntax.Node) bool { return p.Attr(syntax.AttrVariadic) != "" }
	switch r.row.Rows.Reach {
	case "position":
		labeled := func(v syntax.Node) bool { return v.Parent().Kind() == syntax.Argument && v.Parent().Label() != "" }
		restricted := func(p syntax.Node) bool {
			by := p.Attr(syntax.AttrBy)
			return varies(p) || by == "name" || by == "position"
		}
		return r.params, len(values) == len(r.params) && !slices.ContainsFunc(r.params, restricted) && !slices.ContainsFunc(values, labeled)
	case "names":
		var out []syntax.Node
		for _, v := range values {
			p := parameterNamed(r.params, v.Parent().Label())
			if !p.Valid() || varies(p) || p.Attr(syntax.AttrBy) == "position" || slices.Contains(out, p) {
				return nil, false
			}
			out = append(out, p)
		}
		return out, true
	}
	return nil, false
}

// restRows reads a call whose arguments are one row, or one row each.
func (e *reader) restRows(r role, params []syntax.Node) ([]Row, bool) {
	args, ok := e.rest(r.at, r.row.Takes, r.row.Rows.At[0])
	if !ok {
		return nil, false
	}
	if r.row.Rows.Reach == "value" {
		return e.eachRow(args, r, params)
	}
	row, ok := cells(r.at, args, params)
	return []Row{row}, ok
}

func (e *reader) eachRow(items []syntax.Node, r role, params []syntax.Node) ([]Row, bool) {
	targets, ok := e.targets(r, params)
	if !ok || len(targets) == 0 || len(items) > maxRows {
		return nil, false
	}
	whole := r.row.Rows.Reach == "names" && len(targets) == 1
	if r.row.Rows.Reach == "value" {
		targets, whole = targets[:1], true
	}
	var out []Row
	for _, item := range items {
		values := []syntax.Node{item}
		if packed, ok := e.packed(item, "position"); ok {
			values = packed // a call that only holds the values of a row
		} else if !whole {
			if values, ok = e.unpack(item, targets); !ok {
				return nil, false
			}
		}
		row, ok := cells(item, values, targets)
		if !ok {
			return nil, false
		}
		out = append(out, row)
	}
	return out, true
}

// targets lists the parameters that a row fills, in its order.
func (e *reader) targets(r role, params []syntax.Node) ([]syntax.Node, bool) {
	if r.row.Rows.Reach != "names" {
		return params, true
	}
	at, _ := e.first(r.at, r.row.Takes, r.row.Rows.Names)
	if !at.Valid() {
		return nil, false
	}
	c, ok := e.Constant(at)
	if !ok {
		return nil, false
	}
	var names []string
	if c.Literal.Form == "text" {
		names = strings.Split(c.Literal.Value, ",")
	}
	for _, item := range c.Items {
		names = append(names, item.Literal.Value)
	}
	var out []syntax.Node
	for _, name := range names {
		if name = strings.TrimSpace(name); name == "" {
			continue
		}
		p := parameterNamed(params, name)
		if !p.Valid() {
			return nil, false
		}
		out = append(out, p)
	}
	return out, true
}

func cells(at syntax.Node, values, targets []syntax.Node) (Row, bool) {
	row := Row{At: at}
	if len(values) > len(targets) {
		return row, false
	}
	for i, v := range values {
		row.Cells = append(row.Cells, Cell{Target: targets[i], Value: v})
	}
	return row, true
}

// textRows cuts a table written as text into cells.
func (e *reader) textRows(r role, params []syntax.Node) ([]Row, bool) {
	at, _ := e.first(r.at, r.row.Takes, r.row.Rows.At)
	if !at.Valid() || r.row.Rows.Separator == "" {
		return nil, false
	}
	items, ok := e.elements(at)
	if !ok {
		return nil, false
	}
	var out []Row
	for _, item := range items {
		text, ok := e.constantText(item)
		if !ok {
			return nil, false
		}
		for _, line := range strings.Split(text, "\n") {
			row, ok := textRow(item, strings.TrimSpace(line), r.row.Rows.Separator, params)
			if !ok {
				return nil, false
			}
			if row.Cells != nil {
				out = append(out, row)
			}
		}
	}
	return out, len(out) > 0 && len(out) <= maxRows
}

func textRow(at syntax.Node, line, separator string, params []syntax.Node) (Row, bool) {
	row := Row{At: at}
	if line == "" {
		return row, true
	}
	parts := strings.Split(line, separator)
	if strings.ContainsAny(line, `'"#`) || len(parts) > len(params) {
		return row, false // quotes and comments follow the framework's own rules
	}
	for i, p := range parts {
		row.Cells = append(row.Cells, Cell{Target: params[i], Text: strings.TrimSpace(p)})
	}
	return row, true
}
