package lifecycle

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxRows = 256

// addRows reads every source of rows of a test. If one cannot be read the
// inputs are unknown, and the test has no rows but a gap.
func (e *reader) addRows(t *Test, f *found) {
	var listed []Row
	var products [][]Row
	var made []syntax.Node
	seenGenerated := false
	var sequence syntax.Node
	hasOtherSource := slices.ContainsFunc(f.sources(), func(r sourced) bool {
		return r.row != nil && (r.row.Rows != nil || r.unknownField("rows"))
	})
	singleLoop := len(f.loops) == 1 && !hasOtherSource
	for _, loop := range f.loops {
		e.relied = append(e.relied, loop.assumed...)
		rows := loop.rows()
		sequence = loop.table.sequence
		if len(rows) == 0 {
			t.unreadRows(loop.at, true)
			return
		}
		if len(loop.table.consts) > 0 && len(loop.table.consts) != len(rows) {
			t.unreadRows(loop.at, true)
			return
		}
		if len(loop.table.consts) == len(rows) {
			var ownerBody syntax.Node
			if f.parent != nil {
				ownerBody = f.parent.body.body()
			}
			loopBody := loop.at.One(syntax.PartBody)
			tableLocal := ownerBody.Valid() && loop.table.at.Valid() && within(loop.table.at, ownerBody)
			var (
				sharedChecked bool
				shared        map[syntax.Node]bool
			)
			for i := range rows {
				item := loop.table.consts[i]
				var all []CellDoubt
				e.collectDoubt(item, true, nil, &all)
				if len(all) == 0 {
					continue
				}
				if !sharedChecked {
					sharedChecked = true
					shared = sharedConstNodes(loop.table.consts)
				}
				for _, d := range all {
					// If the doubt occurs in the loop body before test registration and the
					// registration itself reads the doubted part, fail closed as unsupported.
					if loopBody.Valid() && within(d.At, loopBody) && !within(d.At, t.Body) &&
						e.registrationReadsDoubt(f.decl, t.Body, loop.at, item, d) {
						t.RowsUnknown = true
						t.Gaps = append(t.Gaps, Gap{
							At:     loop.at,
							Reason: "a row is passed to a call before its test is registered (unsupported)",
							Rows:   true,
							Values: true,
						})
						return
					}
					part := d.Part
					if !part.Valid() {
						part = item.At
					}
					d.Shared = part.Valid() && shared[part]
					// Omit doubt at row start only when a fresh cell in a single local loop
					// is reached solely through this loop's own item.
					canOmit := tableLocal && singleLoop && d.Via == loop.at && !d.Shared && within(d.At, t.Body)
					if !canOmit {
						rows[i].Cells[0].Doubt = append(rows[i].Cells[0].Doubt, d)
					}
				}
			}
		}
		products = append(products, rows)
	}
	for _, r := range f.sources() {
		if r.row == nil || r.row.Rows == nil && !r.unknownField("rows") {
			continue
		}
		if r.row.Rows != nil && r.row.Rows.Source == "generated" {
			if seenGenerated {
				t.unreadRows(r.at, false)
				return
			}
			got, ok := generatedRows(e, r)
			if !ok {
				t.unreadRows(r.at, false)
				return
			}
			seenGenerated = true
			made = append(made, got...)
			continue
		}
		rows, ok := e.sourceRows(r.role, r.params)
		if !ok || len(rows) == 0 {
			t.unreadRows(r.at, false) // a row can have marks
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
		t.unreadRows(f.decl, len(products) == len(f.loops))
		return
	}
	if len(made) > 0 && len(rows) > 0 {
		targets, _ := rowTargets(rows)
		for _, p := range targets {
			if slices.Contains(made, p) {
				t.unreadRows(f.decl, false)
				return
			}
		}
	}
	for i, row := range rows {
		rows[i].LiteralHash = e.literalHash(row, t.Declaration, sequence)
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

func (t *Test) unreadRows(at syntax.Node, values bool) {
	t.RowsUnknown = true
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
				next = append(next, Row{At: b.At, Cells: slices.Concat(a.Cells, b.Cells), MaySkip: a.MaySkip || b.MaySkip})
			}
		}
		out = next
	}
	return out, len(out) <= maxRows
}

func rowTargets(rows []Row) (out []syntax.Node, names []string) {
	for _, r := range rows {
		for _, c := range r.Cells {
			if key := c.keyTarget(); key.Valid() && !slices.Contains(out, key) {
				out = append(out, key)
			}
			if c.Target.Valid() && !slices.Contains(out, c.Target) {
				out = append(out, c.Target)
				if c.Name != "" {
					names = append(names, c.Name)
				}
			}
		}
	}
	return out, names
}

// RowOrder distinguishes an identical layout from names that crossed slots.
// A rename alone proves neither.
// The order of reads in the test body says nothing about registration.
func (t *Test) RowOrder(other *Test) (same, crossed bool) {
	targets := func(t *Test) []Cell {
		if len(t.Rows) == 0 || len(t.Rows[0].Cells) < 2 || t.Rows[0].Cells[0].Name != "" {
			return nil
		}
		first := t.Rows[0].Cells
		for _, row := range t.Rows[1:] {
			if !slices.EqualFunc(first, row.Cells, func(a, b Cell) bool {
				return a.Target == b.Target && a.keyTarget() == b.keyTarget()
			}) {
				return nil
			}
		}
		return first
	}
	positions := func(cells []Cell) map[string]int {
		out := map[string]int{}
		for i, c := range cells {
			for k, n := range [...]syntax.Node{c.Target, c.keyTarget()} {
				if !n.Valid() {
					if k == 0 {
						return nil
					}
					continue
				}
				switch n.Kind() {
				case syntax.Parameter:
					n = n.One(syntax.PartTarget)
				case syntax.Binding:
					n = n.One(syntax.PartTargets)
				}
				if !n.Valid() || n.Kind() != syntax.Name || n.Name() == "" || out[n.Name()] != 0 {
					return nil
				}
				out[n.Name()] = 2*i + k + 1
			}
		}
		return out
	}
	left, right := positions(targets(t)), positions(targets(other))
	same = len(left) != 0 && len(left) == len(right)
	for name, pos := range left {
		if next := right[name]; next != pos {
			same = false
			if next != 0 {
				return false, true
			}
		}
	}
	return same, false
}

func (c Cell) keyTarget() syntax.Node {
	if c.Key != nil {
		return c.Key.Target
	}
	return syntax.Node{}
}

// RowArities reports the producer signature for row cells: each loop target
// records 0 and each callback owner records its formal parameter count.
func (t *Test) RowArities() []int {
	var owners []syntax.Node
	var widths []int
	targets, _ := rowTargets(t.Rows)
	for _, target := range targets {
		if !target.Valid() {
			return nil
		}
		if target.Kind() != syntax.Parameter {
			widths = append(widths, 0)
			continue
		}
		owner := target.Parent()
		if !slices.Contains(owners, owner) {
			owners = append(owners, owner)
			width := len(callableOf(owner).parameters())
			if width == 0 {
				return nil
			}
			widths = append(widths, width)
		}
	}
	return widths
}

// An iteration is read when the first registration in its body is reached.
// Only a complete typed sequence proves zero trips. Runner-supplied tables
// have their own empty-input semantics.
type iteration struct {
	at syntax.Node
	*iterationInputs
}

type iterationInputs struct {
	table   entrySource
	items   []syntax.Node
	assumed []resolve.Assumption
}

func (i *iteration) empty(e *reader) bool {
	if i.iterationInputs == nil {
		i.iterationInputs = &iterationInputs{}
		if over := i.at.One(syntax.PartOver); over.Valid() {
			i.assumed = e.gather(func() {
				items, table, ok := e.elements(over, e.loopSource)
				if ok {
					i.items, i.table = items, table
				}
			})
		}
	}
	return i.table.sequence.Valid() && len(i.items) == 0 && len(i.assumed) == 0 &&
		!i.at.Tree().HasLoss() && !i.table.sequence.Tree().HasLoss()
}

func (i iteration) rows() []Row {
	key, value := i.at.IterationTargets()
	if key.Valid() && key.Kind() == syntax.Binding {
		key = key.One(syntax.PartTargets)
	}
	keyed := key.Valid() && i.table.other.Valid()
	if key.Valid() && key.Kind() == syntax.Pattern && key.Attr(syntax.AttrForm) == "any" {
		key = syntax.Node{}
	}
	position := i.table.sequence.Valid() && key.Valid()
	if !value.Valid() && !position || key.Valid() && key.Kind() != syntax.Name {
		return nil
	}
	var out []Row
	for p, item := range i.items {
		cell := Cell{Target: value, Value: item}
		if position || keyed {
			cell.Key = &LoopKey{Loop: i.at, Target: key, Map: i.table.other, Position: p}
		}
		out = append(out, Row{At: item, Cells: []Cell{cell}})
	}
	return out
}

// Inspect syntax only. Names are allowed as field labels of an explicit
// record, never as references to a value or a computed map key.
func literalCell(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	if n.Kind() != syntax.Collection {
		return n.Kind() == syntax.Literal && n.Literal().Complete
	}
	typ := n.One(syntax.PartType)
	if !typ.Valid() && n.Parent().Valid() && n.Parent().Kind() == syntax.Entry && n.Parent().Parent().Valid() {
		typ = n.Parent().Parent().One(syntax.PartType).ElementType()
	}
	form := n.Attr(syntax.AttrForm)
	if typ.Valid() {
		form = typ.Attr(syntax.AttrForm)
	}
	switch form {
	case "list", "array", "map", "record", "tuple":
	default:
		return false
	}
	record := typ.Valid() && form == "record"
	for _, e := range n.All(syntax.PartEntries) {
		if e.Kind() != syntax.Entry || e.Attr(syntax.AttrSpread) != "" || !literalCell(e.One(syntax.PartValue)) {
			return false
		}
		if key := e.One(syntax.PartKey); key.Valid() && !(record && key.Kind() == syntax.Name) && !literalCell(key) {
			return false
		}
	}
	return true
}

// sourceRows reads the rows that one annotation or link supplies.
func (e *reader) sourceRows(r role, params []syntax.Node) ([]Row, bool) {
	from := r.row.Rows
	if from == nil || r.unknownField("rows") || from.Reach != "names" && slices.ContainsFunc(params, variadic) {
		return nil, false
	}
	if from.Source == "values" || from.Source == "product" {
		if len(from.At) == 1 && from.At[0].From == "rest" {
			return e.restRows(r, params)
		}
		if at, _ := e.first(r.at, r.row.Takes, from.At); at.Valid() {
			accept := rowSequence
			if from.Reach == "arrays" {
				accept = rowList
			}
			if items, table, ok := e.elements(at, accept); ok {
				return e.eachRow(items, table.consts, r, params)
			}
		}

	}
	return nil, false
}

// Cells bind a single value. A rest parameter would collect a sequence.
func variadic(p syntax.Node) bool { return p.Attr(syntax.AttrVariadic) != "" }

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

	switch r.row.Rows.Reach {
	case "position":
		labeled := func(v syntax.Node) bool { return v.Parent().Kind() == syntax.Argument && v.Parent().Label() != "" }
		restricted := func(p syntax.Node) bool {
			by := p.Attr(syntax.AttrBy)
			return variadic(p) || by == "name" || by == "position"
		}
		return r.params, len(values) == len(r.params) && !slices.ContainsFunc(r.params, restricted) && !slices.ContainsFunc(values, labeled)
	case "names":
		var out []syntax.Node
		for _, v := range values {
			p := parameterNamed(r.params, v.Parent().Label())
			if !p.Valid() || variadic(p) || p.Attr(syntax.AttrBy) == "position" || slices.Contains(out, p) {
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
	if r.row.Rows.Reach == "value" || r.row.Rows.Reach == "arrays" {
		return e.eachRow(args, nil, r, params)
	}
	row, ok := cells(r.at, args, params, false)
	return []Row{row}, ok
}

func (e *reader) eachRow(items []syntax.Node, consts []resolve.Constant, r role, params []syntax.Node) ([]Row, bool) {
	targets, whole := e.targets(r, params)
	if len(targets) == 0 || len(items) > maxRows {
		return nil, false
	}
	reach := r.row.Rows.Reach
	switch reach {
	case "value":
		targets, whole = targets[:1], true
	case "arrays":
		var known bool
		whole, known = wholeRows(items)
		if !known {
			return nil, false
		}
	}
	var out []Row
	for i, item := range items {
		var values []syntax.Node
		var state packing
		if reach != "arrays" {
			values, state = e.packed(item, "position")
		}
		if state != packedValues {
			var ok bool
			values, ok = e.unpack(item, targets, reach, whole)
			if !ok {
				return nil, false
			}
		}
		row, ok := cells(item, values, targets, reach == "names")
		if !ok {
			return nil, false
		}
		if len(consts) == len(items) {
			if !e.attachRowDoubts(&row, consts[i], whole) {
				return nil, false
			}
		} else if len(consts) > 0 {
			return nil, false
		}
		row.MaySkip = state == unreadPack
		out = append(out, row)
	}
	return out, true
}

func (e *reader) attachRowDoubts(row *Row, item resolve.Constant, whole bool) bool {
	if rowUse := e.usesMayWrite(item); rowUse.Valid() {
		d := CellDoubt{At: doubtSite(rowUse)}
		for j := range row.Cells {
			row.Cells[j].Doubt = append(row.Cells[j].Doubt, d)
		}
		return true
	}
	for j := range row.Cells {
		c := &row.Cells[j]
		if whole && item.At == c.Value {
			e.collectDoubt(item, true, nil, &c.Doubt)
			continue
		}
		if !whole && j < len(item.Items) && item.Items[j].At == c.Value {
			e.collectDoubt(item.Items[j], true, nil, &c.Doubt)
			continue
		}
		found, ok := findConst(item, c.Value)
		if !ok {
			if e.anyMayChange(item) {
				return false
			}
			continue
		}
		e.collectDoubt(found, true, nil, &c.Doubt)
	}
	return true
}

// registrationReadsDoubt reports whether decl (outside body) reads the part
// of item that d may mutate before the test body runs.
func (e *reader) registrationReadsDoubt(decl, body, loop syntax.Node, item resolve.Constant, d CellDoubt) bool {
	if !decl.Valid() {
		return true
	}
	_, loopItem := loop.IterationTargets()
	if !loopItem.Valid() {
		return true
	}
	if loopItem.Kind() == syntax.Binding {
		loopItem = loopItem.One(syntax.PartTargets)
	}
	itemID := e.entryIdentity(loopItem)
	if !itemID.Binding.Scope.Valid() && !itemID.Decl.Valid() {
		return true
	}
	doubted := d.Part
	if !doubted.Valid() {
		doubted = item.At
	}
	copiedWhole := e.copiesRecord(doubted)
	path, foundPath := constFieldPath(item, doubted)
	var walk func(n syntax.Node) bool
	walk = func(n syntax.Node) bool {
		if !n.Valid() || n == body {
			return false
		}
		if n.Kind() == syntax.Name {
			id := e.entryIdentity(n)
			same := itemID.Binding.Scope.Valid() && id.Binding == itemID.Binding ||
				itemID.Decl.Valid() && id.Decl == itemID.Decl
			if same {
				fields := memberChain(n)
				if copiedWhole {
					return e.copiedFieldMayChange(item, fields)
				}
				if !foundPath || len(path) == 0 || pathsOverlap(path, fields) {
					return true
				}
				return false
			}
		}
		return slices.ContainsFunc(n.Children(), walk)
	}
	return walk(decl)
}

func memberChain(n syntax.Node) []string {
	var fields []string
	for cur := n; cur.Parent().Valid() && cur.Parent().Kind() == syntax.Member && cur.Parent().One(syntax.PartObject) == cur; cur = cur.Parent() {
		name := cur.Parent().One(syntax.PartName).Name()
		if name == "" {
			return nil
		}
		fields = append(fields, name)
	}
	return fields
}

func pathsOverlap(a, b []string) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func constFieldPath(root resolve.Constant, target syntax.Node) ([]string, bool) {
	if !target.Valid() {
		return nil, false
	}
	if root.At == target {
		return nil, true
	}
	for i, item := range root.Items {
		var name string
		if i < len(root.Keys) {
			name = root.Keys[i].Literal.Value
		}
		if rest, ok := constFieldPath(item, target); ok {
			if name != "" {
				return append([]string{name}, rest...), true
			}
			return rest, true
		}
	}
	return nil, false
}

func (e *reader) copiedFieldMayChange(c resolve.Constant, fields []string) bool {
	cur := c
	for _, f := range fields {
		next, ok := constField(cur, f)
		if !ok {
			return true
		}
		cur = next
	}
	return e.constMayChangeViaCopy(cur)
}

func constField(c resolve.Constant, name string) (resolve.Constant, bool) {
	for i, k := range c.Keys {
		if k.Literal.Value == name && i < len(c.Items) {
			return c.Items[i], true
		}
	}
	return resolve.Constant{}, false
}

func (e *reader) constMayChangeViaCopy(c resolve.Constant) bool {
	if c.At.Valid() && c.At.Kind() == syntax.Literal {
		return false
	}
	if c.Items != nil && e.copiesRecord(c.At) {
		return slices.ContainsFunc(c.Items, e.constMayChangeViaCopy)
	}
	return true
}

func findConst(c resolve.Constant, at syntax.Node) (resolve.Constant, bool) {
	if !at.Valid() {
		return resolve.Constant{}, false
	}
	if c.At == at {
		return c, true
	}
	for _, k := range c.Keys {
		if got, ok := findConst(k, at); ok {
			return got, true
		}
	}
	for _, item := range c.Items {
		if got, ok := findConst(item, at); ok {
			return got, true
		}
	}
	return resolve.Constant{}, false
}

// targets returns the parameters in row order and whether a single name
// written as text takes the row whole. A sequence names columns even at arity one.
func (e *reader) targets(r role, params []syntax.Node) ([]syntax.Node, bool) {
	if r.row.Rows.Reach != "names" {
		return params, false
	}
	names, whole := columnNames(e, r)
	available := make(map[string]syntax.Node, len(params))
	for _, p := range params {
		name := parameterName(p)
		if _, repeated := available[name]; repeated {
			p = syntax.Node{}
		}
		available[name] = p
	}
	var out []syntax.Node
	for _, name := range names {
		p := available[name]
		delete(available, name)
		if !p.Valid() || variadic(p) {
			return nil, false
		}
		out = append(out, p)
	}
	return out, whole
}

// A table can declare its columns even when its values cannot be read.
func columnNames(e *reader, r role) ([]string, bool) {
	at, _ := e.first(r.at, r.row.Takes, r.row.Rows.Names)
	if !at.Valid() {
		return nil, false
	}
	c, ok := e.Constant(at)
	// Column names are static metadata, not bound cells, so any change fails closed.
	if !ok || e.anyMayChange(c) {
		return nil, false
	}
	if _, complete := c.Iteration(e.entryIdentity, e.Constant); !complete {
		return nil, false
	}
	var names []string
	text := c.Literal.Form == "text"
	if text {
		for _, part := range strings.Split(c.Literal.Value, ",") {
			if name := strings.TrimSpace(part); name != "" {
				names = append(names, name)
			}
		}
	} else {
		if !rowSequence(c.At) {
			return nil, false
		}
		for _, item := range c.Items {
			if item.Literal.Form != "text" || item.Literal.Value == "" {
				return nil, false
			}
			names = append(names, item.Literal.Value)
		}
	}
	return names, text && len(names) == 1
}

func cells(at syntax.Node, values, targets []syntax.Node, named bool) (Row, bool) {
	row := Row{At: at}
	if len(values) > len(targets) || named && len(values) != len(targets) {
		return row, false
	}
	for i, v := range values {
		c := Cell{Target: targets[i], Value: v}
		if named {
			c.Name = parameterName(c.Target)
		}
		row.Cells = append(row.Cells, c)
	}
	return row, true
}
