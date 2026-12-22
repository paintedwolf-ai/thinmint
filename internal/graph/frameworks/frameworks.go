// Package frameworks declares what test framework names mean. A table binds
// a framework through parsed structure and gives each name one effect. Tables
// carry no rule, severity or advice. Further tables load only from a path the
// user names.
package frameworks

import (
	"crypto/sha256"
	"embed"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// Effects form the closed vocabulary a name can have.
const (
	Check           = "check"
	Interaction     = "interaction"
	Output          = "output"
	Failure         = "failure"
	Skip            = "skip"
	Setup           = "setup"
	Teardown        = "teardown"
	ExpectedFailure = "expected_failure"
	ScopedState     = "scoped_state"
	Registration    = "registration"
	Double          = "double"
	Wildcard        = "wildcard"
	Ambient         = "ambient"
	LenientMark     = "lenient_mark"
	None            = "none"
)

var effects = []string{Check, Interaction, Output, Failure, Skip, Setup, Teardown, ExpectedFailure, ScopedState, Registration, Double, Wildcard, Ambient, LenientMark, None}

// Check kinds come from the engine's check vocabulary. Predicate decomposes
// its actual operand into the comparison it states.
var kinds = []string{"allclose", "array_equal", "condition", "contains", "equal", "excludes", "falsy", "ge", "gt", "identity", "interaction", "le", "length", "lt", "nonempty", "nonidentity", "not_equal", "numpy_equal", "pattern", "predicate", "present", "subset", "throws", "truthy", "type", "variant"}

// Roles name operand positions. Canonical order is actual, then expected.
const (
	Actual    = "actual"
	Expected  = "expected"
	Message   = "message"
	Tolerance = "tolerance"
)

var roles = []string{Actual, Expected, Message, Tolerance}

const maxPosition = 16

// Binding kinds say which parsed structure establishes a framework.
const (
	Import    = "import"    // a resolved import path or module
	Global    = "global"    // an ambient identifier the framework's runner defines
	Qualifier = "qualifier" // a module-qualified name such as pytest.raises
	Receiver  = "receiver"  // a method on the conventional instance name
	Handle    = "handle"    // a method on the test's bound handle parameter
	Member    = "member"    // a method name on any value, used for test doubles
	Macro     = "macro"     // a macro invocation
)

var bindings = []string{Import, Global, Qualifier, Receiver, Handle, Member, Macro}

var registrations = []string{"test", "suite", "rows", "skip"}

// Failure modes declare what a failing check does at runtime under default
// framework behavior (never assuming optional flags like throw_on_failure).
const (
	FailureThrow  = "throw"
	FailureRecord = "record"
	// FailureRecordThrow marks the test failed and then throws, so a handler
	// that catches the error does not rescue the test.
	FailureRecordThrow = "record_throw"
)

var failureModes = []string{FailureThrow, FailureRecord, FailureRecordThrow}

// Meanings say what an argument beyond the compared values contributes.
// A tolerance meaning is also the variant of the approximate check it makes.
const (
	Absolute       = "absolute"
	Percent        = "percent"
	DecimalPlaces  = "decimal_places"
	SourceLocation = "source_location"
)

var (
	toleranceMeanings = []string{Absolute, Percent, DecimalPlaces}
	meanings          = append([]string{Message, SourceLocation}, toleranceMeanings...)
)

// Argument types select the overload an unlabeled trailing argument binds.
const (
	Text     = "text"
	Integer  = "integer"
	Real     = "real"
	Callable = "callable"
)

var argumentTypes = []string{Text, Integer, Real, Callable}

type Entry struct {
	Effect, Kind, Variant, FailureMode string
	// Roles holds the role at each argument position, empty when ignored.
	// Rest takes every argument in order.
	Roles []string
	Rest  bool
	// Trailing maps the static type of an argument after the compared values to
	// its meaning. An argument of any other type leaves the check unmodeled.
	Trailing map[string]string
	// Labels maps argument names, or the link that completes a matcher, to a
	// meaning. The table declares them once for all of its checks.
	Labels map[string]string
	// Literal is a fixed expected operand, null or undefined.
	Literal                                          string
	Negate, Fatal, Callable, Positional, AutoMembers bool
	// Short says what fewer arguments than roles produce: condition or unknown.
	Short string
	// Context is the effect when the name opens a block, such as a with-statement.
	Context      string
	Registration string
	// Arity is the exact argument count the name needs, or -1 for any.
	Arity int
	// RootTypes names the root failure types accepted by an expected-failure check.
	RootTypes []string
}

// Binding is one structure that establishes a table. Prefix limits which
// unlisted names a receiver or qualifier binding claims. Export and Role give
// an imported or ambient name a structural role. Label groups test files.
// HandleFirst says the first argument of every call is the test's bound
// handle, which is not an operand. MessageFirst says an optional diagnostic
// message may appear as the leading argument when one extra argument is given.
type Binding struct {
	Kind, Value, Prefix, Export, Role, Label string
	Fatal, HandleFirst, MessageFirst         bool
}

type Table struct {
	Framework   string
	FailureMode string
	Surfaces    []string
	Bindings    []Binding
	Names       map[string]Entry
	Unlisted    *Entry
	Source      string
}

// Lookup returns the entry a name has under this table. Unlisted names fall
// back to the table's declared default, if any.
func (t *Table) Lookup(name string) (Entry, bool) {
	if t == nil {
		return Entry{}, false
	}
	if e, ok := t.Names[name]; ok {
		return e, true
	}
	if t.Unlisted != nil {
		return *t.Unlisted, true
	}
	return Entry{}, false
}

func (t *Table) surface(s string) bool { return slices.Contains(t.Surfaces, s) }

// Set is an immutable collection of tables.
type Set struct {
	Tables []*Table
	digest string
}

// Digest identifies the loaded tables. Nil means the builtin tables.
func (s *Set) Digest() string {
	if s == nil {
		return defaults.digest
	}
	return s.digest
}

// Bound returns the table and binding that a structure establishes on a
// surface. Later tables, such as user tables, cannot replace a builtin one.
func (s *Set) Bound(surface, kind, value string) (*Table, Binding, bool) {
	if s == nil {
		return nil, Binding{}, false
	}
	for _, t := range s.Tables {
		if !t.surface(surface) {
			continue
		}
		for _, b := range t.Bindings {
			if b.Kind == kind && b.Value == value {
				return t, b, true
			}
		}
	}
	return nil, Binding{}, false
}

// Name resolves a name bound through a prefix-qualified binding, such as
// self.assertEqual or pytest.raises. It returns the table and the member name.
func (s *Set) Name(surface, kind, value, name string) (*Table, Binding, Entry, bool) {
	t, b, ok := s.Bound(surface, kind, value)
	if !ok {
		return nil, Binding{}, Entry{}, false
	}
	if e, ok := t.Names[name]; ok {
		return t, b, e, true
	}
	if t.Unlisted == nil {
		return nil, Binding{}, Entry{}, false
	}
	switch b.Kind {
	case Receiver, Qualifier:
		if b.Prefix == "" || !strings.HasPrefix(name, b.Prefix) {
			return nil, Binding{}, Entry{}, false
		}
	}
	return t, b, *t.Unlisted, true
}

// Exports returns the role an imported or ambient name has.
func (s *Set) Export(surface, kind, value, name string) string {
	if s == nil {
		return ""
	}
	for _, t := range s.Tables {
		if !t.surface(surface) {
			continue
		}
		for _, b := range t.Bindings {
			if b.Kind == kind && b.Value == value && b.Export == name {
				return b.Role
			}
		}
	}
	return ""
}

// Label returns the grouping label an import establishes, if any.
func (s *Set) Label(surface, value string) string {
	if s == nil {
		return ""
	}
	for _, t := range s.Tables {
		if !t.surface(surface) {
			continue
		}
		for _, b := range t.Bindings {
			if b.Kind == Import && b.Value == value && b.Export == "" && b.Label != "" {
				return b.Label
			}
		}
	}
	return ""
}

// Role returns the table whose binding gives an exported name this role.
func (s *Set) Role(surface, role string) (*Table, Binding, bool) {
	if s == nil {
		return nil, Binding{}, false
	}
	for _, t := range s.Tables {
		if !t.surface(surface) {
			continue
		}
		for _, b := range t.Bindings {
			if b.Role == role {
				return t, b, true
			}
		}
	}
	return nil, Binding{}, false
}

// Members returns every name with the given effect bound through a kind.
func (s *Set) Members(surface, kind, value, effect string) []string {
	t, _, ok := s.Bound(surface, kind, value)
	if !ok {
		return nil
	}
	var out []string
	for name, e := range t.Names {
		if e.Effect == effect {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out
}

// Frameworks returns the sorted names of framework tables that bind on surface.
func (s *Set) Frameworks(surface string) []string {
	if s == nil {
		s = defaults
	}
	var out []string
	for _, t := range s.Tables {
		if t.surface(surface) {
			out = append(out, t.Framework)
		}
	}
	slices.Sort(out)
	return out
}

// HasEntry reports whether any framework table bound on surface contains a
// listed entry satisfying match.
func (s *Set) HasEntry(surface string, match func(Entry) bool) bool {
	if s == nil {
		s = defaults
	}
	for _, t := range s.Tables {
		if !t.surface(surface) {
			continue
		}
		for _, e := range t.Names {
			if match(e) {
				return true
			}
		}
	}
	return false
}

//go:embed tables/*.yaml
var builtin embed.FS

var sources = func() []docload.Source {
	entries, err := builtin.ReadDir("tables")
	if err != nil {
		panic(err)
	}
	var out []docload.Source
	for _, e := range entries {
		data, err := builtin.ReadFile(path.Join("tables", e.Name()))
		if err != nil {
			panic(err)
		}
		out = append(out, docload.Source{Name: "frameworks/" + e.Name(), Data: data})
	}
	return out
}()

var defaults = func() *Set {
	s, err := build(sources)
	if err != nil {
		panic(err)
	}
	return s
}()

// Builtin returns the tables compiled into thinmint.
func Builtin() *Set { return defaults }

// Load adds the tables at a trusted path to the builtin tables.
func Load(p string) (*Set, error) {
	if p == "" {
		return defaults, nil
	}
	extra, err := docload.Load(p)
	if err != nil {
		return nil, err
	}
	return build(append(slices.Clone(sources), extra...))
}

func build(sources []docload.Source) (*Set, error) {
	h := sha256.New()
	set := &Set{}
	seen := map[string]string{}
	bound := map[string]string{}
	for _, src := range sources {
		fmt.Fprintf(h, "%d:%s%d:%s", len(src.Name), src.Name, len(src.Data), src.Data)
		doc, err := docload.Decode(src)
		if err != nil {
			return nil, err
		}
		t, err := table(doc)
		if err != nil {
			return nil, err
		}
		t.Source = src.Name
		if prior, dup := seen[t.Framework]; dup {
			return nil, doc.Errorf("framework %q already declared in %s", t.Framework, prior)
		}
		seen[t.Framework] = src.Name
		for _, s := range t.Surfaces {
			for _, b := range t.Bindings {
				key := s + "\x00" + b.Kind + "\x00" + b.Value + "\x00" + b.Export
				if prior, dup := bound[key]; dup {
					return nil, doc.Errorf("%s binding %q on %s already belongs to %s", b.Kind, b.Value, s, prior)
				}
				bound[key] = t.Framework
			}
		}
		set.Tables = append(set.Tables, t)
	}
	set.digest = fmt.Sprintf("%x", h.Sum(nil))[:24]
	return set, nil
}

type fields struct {
	doc  *docload.Node
	used map[string]bool
}

func object(doc *docload.Node) (*fields, error) {
	if !doc.IsObject() {
		return nil, doc.Errorf("expected an object")
	}
	return &fields{doc: doc, used: map[string]bool{}}, nil
}

func (f *fields) get(key string) (*docload.Node, bool) {
	f.used[key] = true
	return f.doc.Field(key)
}

func (f *fields) text(key string, required bool) (string, error) {
	v, ok := f.get(key)
	if !ok {
		if required {
			return "", f.doc.Errorf("missing %q", key)
		}
		return "", nil
	}
	s, ok := v.Text()
	if !ok || s == "" {
		return "", v.Errorf("%q must be non-empty text", key)
	}
	return s, nil
}

func (f *fields) flag(key string) (bool, error) {
	v, ok := f.get(key)
	if !ok {
		return false, nil
	}
	b, ok := v.Bool()
	if !ok {
		return false, v.Errorf("%q must be a boolean", key)
	}
	return b, nil
}

func (f *fields) list(key string) ([]string, error) {
	v, ok := f.get(key)
	if !ok {
		return nil, nil
	}
	if !v.IsList() {
		return nil, v.Errorf("%q must be a list", key)
	}
	var out []string
	for _, item := range v.Items() {
		s, ok := item.Text()
		if !ok || s == "" {
			return nil, item.Errorf("%q items must be non-empty text", key)
		}
		out = append(out, s)
	}
	return out, nil
}

func (f *fields) close() error {
	for _, k := range f.doc.Keys() {
		if !f.used[k] {
			v, _ := f.doc.Field(k)
			return v.Errorf("unknown field %q", k)
		}
	}
	return nil
}

// meanings reads a map whose values are argument meanings.
func (f *fields) meanings(key string, keys []string) (map[string]string, error) {
	v, ok := f.get(key)
	if !ok {
		return nil, nil
	}
	if !v.IsObject() || len(v.Keys()) == 0 {
		return nil, v.Errorf("%q maps arguments to meanings", key)
	}
	out := map[string]string{}
	for _, k := range v.Keys() {
		item, _ := v.Field(k)
		if keys != nil {
			if err := oneOf(item, "argument type", k, keys); err != nil {
				return nil, err
			}
		}
		meaning, ok := item.Text()
		if !ok || meaning == "" {
			return nil, item.Errorf("%q values must be non-empty text", key)
		}
		if err := oneOf(item, "meaning", meaning, meanings); err != nil {
			return nil, err
		}
		out[k] = meaning
	}
	return out, nil
}

func oneOf(doc *docload.Node, key, v string, allowed []string) error {
	if v != "" && !slices.Contains(allowed, v) {
		return doc.Errorf("unknown %s %q", key, v)
	}
	return nil
}

func table(doc *docload.Node) (*Table, error) {
	f, err := object(doc)
	if err != nil {
		return nil, err
	}
	t := &Table{Names: map[string]Entry{}}
	if t.Framework, err = f.text("framework", true); err != nil {
		return nil, err
	}
	if t.FailureMode, err = f.text("failure_mode", false); err != nil {
		return nil, err
	}
	if err := oneOf(doc, "failure_mode", t.FailureMode, failureModes); err != nil {
		return nil, err
	}
	if t.Surfaces, err = f.list("surfaces"); err != nil {
		return nil, err
	}
	if len(t.Surfaces) == 0 {
		return nil, doc.Errorf("missing %q", "surfaces")
	}
	bind, ok := f.get("bind")
	if !ok || !bind.IsList() || len(bind.Items()) == 0 {
		return nil, doc.Errorf("a table needs at least one binding in %q", "bind")
	}
	for _, item := range bind.Items() {
		b, err := binding(item)
		if err != nil {
			return nil, err
		}
		t.Bindings = append(t.Bindings, b)
	}
	labels, err := f.meanings("labels", nil)
	if err != nil {
		return nil, err
	}
	applyDefaults := func(e *Entry) {
		if e.Effect == Check || e.Effect == Interaction {
			e.Labels = labels
		}
		if e.FailureMode == "" && t.FailureMode != "" && (e.Effect == Check || e.Effect == Interaction || e.Effect == Failure) {
			e.FailureMode = t.FailureMode
		}
	}
	if u, ok := f.get("unlisted"); ok {
		e, err := entry(u)
		if err != nil {
			return nil, err
		}
		applyDefaults(&e)
		t.Unlisted = &e
	}
	if names, ok := f.get("names"); ok {
		if !names.IsObject() {
			return nil, names.Errorf("%q must be an object", "names")
		}
		for _, k := range names.Keys() {
			v, _ := names.Field(k)
			e, err := entry(v)
			if err != nil {
				return nil, err
			}
			applyDefaults(&e)
			t.Names[k] = e
		}
	}
	return t, f.close()
}

func binding(doc *docload.Node) (Binding, error) {
	f, err := object(doc)
	if err != nil {
		return Binding{}, err
	}
	var b Binding
	for _, k := range bindings {
		v, err := f.text(k, false)
		if err != nil {
			return b, err
		}
		if v == "" {
			continue
		}
		if b.Kind != "" {
			return b, doc.Errorf("a binding names exactly one structure")
		}
		b.Kind, b.Value = k, v
	}
	if b.Kind == "" {
		return b, doc.Errorf("a binding needs one of %s", strings.Join(bindings, ", "))
	}
	if b.Prefix, err = f.text("prefix", false); err != nil {
		return b, err
	}
	if b.Export, err = f.text("export", false); err != nil {
		return b, err
	}
	if b.Role, err = f.text("role", false); err != nil {
		return b, err
	}
	if b.Label, err = f.text("label", false); err != nil {
		return b, err
	}
	if (b.Export == "") != (b.Role == "") {
		return b, doc.Errorf("%q and %q go together", "export", "role")
	}
	if b.Fatal, err = f.flag("fatal"); err != nil {
		return b, err
	}
	if b.HandleFirst, err = f.flag("handle_first"); err != nil {
		return b, err
	}
	if b.MessageFirst, err = f.flag("message_first"); err != nil {
		return b, err
	}
	return b, f.close()
}

func entry(doc *docload.Node) (Entry, error) {
	f, err := object(doc)
	if err != nil {
		return Entry{}, err
	}
	e := Entry{Arity: -1}
	if v, ok := f.get("arity"); ok {
		n, ok := v.Count()
		if !ok || n >= maxPosition {
			return e, v.Errorf("%q must be a count below %d", "arity", maxPosition)
		}
		e.Arity = n
	}
	if e.Effect, err = f.text("effect", true); err != nil {
		return e, err
	}
	if err := oneOf(doc, "effect", e.Effect, effects); err != nil {
		return e, err
	}
	for key, dst := range map[string]*string{"kind": &e.Kind, "variant": &e.Variant, "literal": &e.Literal, "short": &e.Short, "context": &e.Context, "registration": &e.Registration, "failure_mode": &e.FailureMode} {
		if *dst, err = f.text(key, false); err != nil {
			return e, err
		}
	}
	for key, dst := range map[string]*bool{"rest": &e.Rest, "negate": &e.Negate, "fatal": &e.Fatal, "callable": &e.Callable, "positional": &e.Positional, "auto_members": &e.AutoMembers} {
		if *dst, err = f.flag(key); err != nil {
			return e, err
		}
	}
	if e.RootTypes, err = f.list("root_types"); err != nil {
		return e, err
	}
	if len(e.RootTypes) > 0 && e.Effect != ExpectedFailure && e.Context != ExpectedFailure && e.Kind != "throws" {
		return e, doc.Errorf("%q is only valid on expected-failure entries", "root_types")
	}
	if ops, ok := f.get("operands"); ok {
		if !ops.IsObject() {
			return e, ops.Errorf("%q maps roles to argument positions", "operands")
		}
		for _, role := range ops.Keys() {
			v, _ := ops.Field(role)
			if err := oneOf(v, "role", role, roles); err != nil {
				return e, err
			}
			at, ok := v.Count()
			if !ok || at >= maxPosition {
				return e, v.Errorf("role %q position out of range 0 to %d", role, maxPosition-1)
			}
			for len(e.Roles) <= at {
				e.Roles = append(e.Roles, "")
			}
			if e.Roles[at] != "" {
				return e, v.Errorf("position %d already has role %q", at, e.Roles[at])
			}
			e.Roles[at] = role
		}
	}
	if err := oneOf(doc, "kind", e.Kind, kinds); err != nil {
		return e, err
	}
	if e.Trailing, err = f.meanings("trailing", argumentTypes); err != nil {
		return e, err
	}
	if e.Trailing != nil && !slices.Contains(e.Roles, Expected) {
		return e, doc.Errorf("%q follows an expected operand", "trailing")
	}
	if e.Kind == "allclose" {
		if err := oneOf(doc, "allclose variant", e.Variant, toleranceMeanings); err != nil {
			return e, err
		}
	}
	if err := oneOf(doc, "literal", e.Literal, []string{"null", "undefined", "true", "false", "unknown"}); err != nil {
		return e, err
	}
	if err := oneOf(doc, "short", e.Short, []string{"condition", "unknown"}); err != nil {
		return e, err
	}
	if err := oneOf(doc, "context", e.Context, []string{ExpectedFailure, ScopedState, Setup, Teardown}); err != nil {
		return e, err
	}
	if err := oneOf(doc, "registration", e.Registration, registrations); err != nil {
		return e, err
	}
	if err := oneOf(doc, "failure_mode", e.FailureMode, failureModes); err != nil {
		return e, err
	}
	switch e.Effect {
	case Check, Interaction:
		if e.Kind == "" {
			return e, doc.Errorf("a %s needs a %q", e.Effect, "kind")
		}
	default:
		if e.Kind != "" || len(e.Roles) > 0 || e.Rest || e.Literal != "" {
			return e, doc.Errorf("only checks and interactions have a kind or operand roles")
		}
	}
	if e.AutoMembers && e.Effect != Double {
		return e, doc.Errorf("%q is only valid on a double", "auto_members")
	}
	if (e.Effect == Registration) != (e.Registration != "") {
		return e, doc.Errorf("a registration names what it registers in %q", "registration")
	}
	if e.Rest && len(e.Roles) > 0 {
		return e, doc.Errorf("%q and %q exclude each other", "rest", "operands")
	}
	return e, f.close()
}
