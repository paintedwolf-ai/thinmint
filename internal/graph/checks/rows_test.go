package checks

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// given resolves each name that a test lists to the import, or to the instance
// of a type, with that full name.
type given struct {
	fake
	names map[string][]string
}

func (g given) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return g.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		return g.Member(g.Identity(n.One(syntax.PartObject)), n)
	case syntax.Name:
		if full := g.names[n.Name()]; full != nil {
			return resolve.Identity{Outcome: resolve.External, Module: full[0], Members: slices.Clone(full[1:])}
		}
	}
	return resolve.Identity{}
}

type rowCase struct{ source, want string }

// readRows reads source by the rows that come with thinmint.
func readRows(t *testing.T, surface, around string, names map[string][]string, cases map[string]rowCase) {
	t.Helper()
	for name, c := range cases {
		tree, err := syntax.Parse("x."+surface, st.Surface(t, surface), []byte(around+c.source))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: given{names: names}, Set: frameworks.Builtin()}
		if got := said(Read(in, firstCall(tree.Root()))); got != c.want {
			t.Errorf("%s %s:\ngot  %s\nwant %s", surface, name, got, c.want)
		}
	}
}

func firstCall(n syntax.Node) syntax.Node {
	if n.Kind() == syntax.Call || n.Kind() == syntax.Member {
		return n
	}
	for _, c := range n.Children() {
		if found := firstCall(c); found.Valid() {
			return found
		}
	}
	return syntax.Node{}
}

func TestExpectRows(t *testing.T) {
	t.Parallel()
	names := map[string][]string{
		"jest":   {"@jest/globals", "expect"},
		"vitest": {"vitest", "expect"},
		"chai":   {"chai", "expect"},
		"page":   {"@playwright/test", "expect"},
		"types":  {"vitest", "expectTypeOf"},
	}
	cases := map[string]rowCase{
		"identity":                  {`jest(x).toBe(3)`, "identity(x expected:3)"},
		"negated":                   {`jest(x).not.toBe(3)`, "nonidentity(x expected:3)"},
		"too many arguments":        {`jest(x).toBe(3, "why")`, "identity(x expected:3)?"},
		"no such matcher":           {`jest(x).toBeShiny()`, "?"},
		"deep":                      {`jest(x).toEqual(3)`, "equal deep ignores_absent(x expected:3)"},
		"strict":                    {`jest(x).toStrictEqual(3)`, "equal deep same_type(x expected:3)"},
		"any instance":              {`jest(x).toEqual(jest.any(String))`, "type(x expected:String)"},
		"anything":                  {`jest(x).toEqual(jest.anything())`, "present(x)"},
		"not containing":            {`jest(x).toEqual(jest.not.stringContaining("a"))`, "excludes(x expected:a)"},
		"containing":                {`jest(x).toEqual(jest.stringContaining("a"))`, "contains(x expected:a)"},
		"instance inside":           {`jest(x).toEqual({a: jest.any(String)})`, "equal deep ignores_absent(x)?"},
		"two places":                {`jest(x).toBeCloseTo(3)`, "equal close(x expected:3 tolerance:2)"},
		"five places":               {`jest(x).toBeCloseTo(3, 5)`, "equal close(x expected:3 tolerance:5)"},
		"text inside":               {`jest(x).toMatch("a")`, "contains(x expected:a)"},
		"members":                   {`jest(x).toMatchObject(y)`, "superset deep partial same_size ignores_absent(x expected:y) assumed"},
		"pattern":                   {`jest(x).toMatch(/a/)`, "pattern(x expected:/a/)"},
		"text or pattern":           {`jest(x).toMatch(y)`, "(x expected:y)?"},
		"throws anything":           {`jest(f).toThrow()`, "must_fail(f)"},
		"throws nothing":            {`jest(f).not.toThrow()`, "not must_fail(f)"},
		"throws a message":          {`jest(f).toThrow("a")`, "containsmust_fail(f expected:a)"},
		"throws a pattern":          {`jest(f).toThrow(/a/)`, "patternmust_fail(f expected:/a/)"},
		"throws something":          {`jest(f).toThrow(y)`, "must_fail(f)?"},
		"called":                    {`jest(f).toHaveBeenCalled()`, "interaction(f)"},
		"called twice":              {`jest(f).toHaveBeenCalledTimes(2)`, "interaction(f count:2)"},
		"called last with":          {`jest(f).toHaveBeenLastCalledWith(3)`, "interaction deep ignores_absent(f position:last item:3)"},
		"second call":               {`jest(f).toHaveBeenNthCalledWith(2, 3)`, "interaction deep ignores_absent(f position:2 item:3)"},
		"size":                      {`jest(x).toHaveLength(3)`, "equal(x expected:3)"},
		"key":                       {`jest(x).toHaveProperty("a.b")`, "has_key(x key:a.b)"},
		"key and value":             {`jest(x).toHaveProperty("a.b", 3)`, "has_key deep ignores_absent(x key:a.b expected:3)"},
		"number of checks":          {`jest.assertions(2)`, "(- count:2)"},
		"link of another library":   {`jest(x).to.equal(3)`, "?"},
		"vitest identity":           {`vitest(x).toBe(3)`, "identity(x expected:3)"},
		"vitest message":            {`vitest(x, "why").toBe(3)`, "identity(x expected:3)"},
		"vitest soft":               {`vitest.soft(x).toBe(3)`, "identity(x expected:3)"},
		"vitest chai link":          {`vitest(x).to.equal(3)`, "equal(x expected:3)"},
		"one of":                    {`vitest(x).toBeOneOf(y)`, "contains deep ignores_absent(y expected:x)"},
		"poll":                      {`vitest.poll(f).toBe(3)`, "?"},
		"chai equal":                {`chai(x).to.equal(3)`, "equal(x expected:3)"},
		"chai deep equal":           {`chai(x).to.deep.equal(3)`, "equal deep same_type(x expected:3)"},
		"chai not deep equal":       {`chai(x).to.not.deep.equal(3)`, "not_equal deep same_type(x expected:3)"},
		"chai true":                 {`chai(x).to.be.true`, "identity(x expected:true)"},
		"no check":                  {`chai(x).to.be`, ""},
		"chai type":                 {`chai(x).to.be.a("string")`, "equal(x expected:string)"},
		"chai include":              {`chai(x).to.include("a")`, "contains(x expected:a)"},
		"chai include something":    {`chai(x).to.include(y)`, "(x expected:y)?"},
		"chai members":              {`chai(x).to.have.members(y)`, "equal ignores_order(x expected:y)"},
		"chai include members":      {`chai(x).to.include.members(y)`, "superset(x expected:y)"},
		"chai include deep members": {`chai(x).to.include.deep.members(y)`, "superset deep(x expected:y)"},
		"chai size":                 {`chai(x).to.have.length(3)`, "equal(x expected:3)"},
		"chai size above":           {`chai(x).to.have.length.above(3)`, "gt(x bound:3)"},
		"chai two flags":            {`chai(x).to.have.deep.nested.property("a", y)`, "?"},
		"playwright text":           {`page(x).toHaveText("a")`, "equal normalized(x expected:a)"},
		"playwright timeout":        {`page(x).toHaveText("a", {timeout: 5})`, "equal normalized(x expected:a limit:5)"},
		"playwright ignoring case":  {`page(x).toHaveText("a", {ignoreCase: true})`, "equal normalized(x expected:a)?"},
		"playwright visible":        {`page(x).toBeVisible()`, "predicate(x)"},
		"playwright not visible":    {`page(x).toBeVisible({visible: false})`, "predicate(x)?"},
		"type":                      {`types(x).toEqualTypeOf(y)`, "type(x expected:y)"},
	}
	for _, surface := range []string{"js", "ts", "tsx"} {
		readRows(t, surface, "", names, cases)
	}
}

func TestAssertRows(t *testing.T) {
	t.Parallel()
	names := map[string][]string{
		"node":     {"node:assert"},
		"strict":   {"node:assert/strict"},
		"chai":     {"chai", "assert"},
		"tape":     {"tape", "Test"},
		"sinon":    {"sinon"},
		"fallback": {"node:assert", "default"},
		"screen":   {"@testing-library/react", "screen"},
		"wait":     {"@testing-library/react", "waitFor"},
	}
	cases := map[string]rowCase{
		"loose":              {`node.equal(x, 3)`, "equal loose(x expected:3)"},
		"strict name":        {`node.strictEqual(x, 3)`, "identity(x expected:3)"},
		"strict mode":        {`strict.equal(x, 3)`, "identity(x expected:3)"},
		"strict member":      {`node.strict.equal(x, 3, "why")`, "identity(x expected:3 message:why)"},
		"partial":            {`node.partialDeepStrictEqual(x, y)`, "superset deep partial in_order same_type(x expected:y)"},
		"throws a pattern":   {`node.throws(f, /a/)`, "patternmust_fail(f expected:/a/)"},
		"throws, message":    {`node.throws(f, "why")`, "must_fail(f message:why)"},
		"chai loose":         {`chai.equal(x, 3)`, "equal loose(x expected:3)"},
		"chai strict":        {`chai.strictEqual(x, 3)`, "equal(x expected:3)"},
		"chai not true":      {`chai.isNotTrue(x)`, "nonidentity(x expected:true)"},
		"chai one of":        {`chai.oneOf(x, y)`, "contains(y expected:x)"},
		"chai include":       {`chai.include(x, "a")`, "contains(x expected:a)"},
		"chai not include":   {`chai.notInclude(x, "a")`, "excludes(x expected:a)"},
		"chai no row":        {`chai.hasAllKeys(x, y)`, "nothing"},
		"tape":               {`tape.equal(x, 3)`, "identity(x expected:3)"},
		"tape alias":         {`tape.is(x, 3, "why")`, "identity(x expected:3 message:why)"},
		"tape loose":         {`tape.looseEqual(x, 3)`, "equal loose(x expected:3)"},
		"tape plan":          {`tape.plan(2)`, "(- count:2)"},
		"tape end":           {`tape.end()`, "(-)"},
		"sinon exactly":      {`sinon.assert.calledWithExactly(f, 3)`, "interaction deep(f item:3)"},
		"sinon any":          {`sinon.assert.calledWithExactly(f, sinon.match.any)`, "interaction deep(f item:{})"},
		"sinon prefix":       {`sinon.assert.calledWith(f, 3)`, "nothing"},
		"default import":     {`fallback.equal(x, 3)`, "equal loose(x expected:3)"},
		"found":              {`screen.getByText("a")`, "predicate(- item:a)"},
		"not found is null":  {`screen.queryByText("a")`, ""},
		"waits":              {`wait(f)`, "holds_checks(f)"},
		"waits a time":       {`wait(f, {timeout: 5})`, "holds_checks(f limit:5)"},
		"waits for mutation": {`wait(f, {container: x})`, "holds_checks(f)?"},
	}
	for _, surface := range []string{"js", "ts", "tsx"} {
		readRows(t, surface, "", names, cases)
	}
}

func TestGoRows(t *testing.T) {
	t.Parallel()
	names := map[string][]string{
		"assert":  {"github.com/stretchr/testify/assert"},
		"require": {"github.com/stretchr/testify/require"},
		"a":       {"github.com/stretchr/testify/assert", "Assertions"},
		"m":       {"github.com/stretchr/testify/mock", "Mock"},
		"cmp":     {"github.com/google/go-cmp/cmp"},
		"reflect": {"reflect"},
		"strings": {"strings"},
		"t":       {"testing", "T"},
	}
	const around = "package p\n\nfunc f() { "
	cases := map[string]rowCase{
		"equal":           {`assert.Equal(t, 3, x) }`, "equal deep same_type(x handle:t expected:3)"},
		"not equal":       {`assert.NotEqual(t, 3, x) }`, "not_equal deep same_type(x handle:t expected:3)"},
		"converted":       {`assert.EqualValues(t, 3, x) }`, "equal deep loose(x handle:t expected:3)"},
		"with a format":   {`assert.Equalf(t, 3, x, "why") }`, "equal deep same_type(x handle:t expected:3 item:why)"},
		"required":        {`require.Equal(t, 3, x) }`, "equal deep same_type(x handle:t expected:3)"},
		"as a method":     {`a.Equal(3, x) }`, "equal deep same_type(x expected:3)"},
		"empty":           {`assert.Empty(t, "0") }`, "empty(0 handle:t)"},
		"size":            {`assert.Len(t, x, 3) }`, "equal(x handle:t expected:3)"},
		"positive":        {`assert.Positive(t, x) }`, "gt(x handle:t bound:0)"},
		"error":           {`assert.Error(t, err) }`, "present(err handle:t)"},
		"no error":        {`assert.NoError(t, err) }`, "absent(err handle:t)"},
		"close":           {`assert.InDelta(t, 3, x, 1) }`, "equal close(x handle:t expected:3 tolerance:1)"},
		"in the end":      {`assert.Eventually(t, f, 5, 1) }`, "predicate(- handle:t predicate:f limit:5 limit:1)"},
		"not a subset":    {`assert.NotSubset(t, x, y) }`, "not superset deep(x handle:t expected:y)"},
		"sets its target": {`assert.ErrorAs(t, err, y) }`, "nothing"},
		"called twice":    {`m.AssertNumberOfCalls(t, "Get", 2) }`, "interaction(m handle:t call:Get count:2)"},
		"a failure":       {`t.Errorf("a") }`, ""},
	}
	readRows(t, "go", around, names, cases)
	for _, name := range []string{"Empty", "NotEmpty"} {
		m, ok := frameworks.Builtin().Row("go", resolve.Identity{Outcome: resolve.External, Module: names["assert"][0], Members: []string{name}})
		if row, _ := m.Check(frameworks.Call{Count: 2}); !ok || !row.Zero {
			t.Errorf("%s does not accept false and 0 as empty", name)
		}
	}

	for source, want := range map[string]string{
		`cmp.Equal(want, got) }`:         "equal deep same_type(got expected:want) passed",
		`cmp.Diff(want, got) }`:          "equal deep same_type(got expected:want) difference",
		`cmp.Diff(want, got, y) }`:       "equal deep same_type(got expected:want)? difference",
		`reflect.DeepEqual(got, want) }`: "equal deep same_type(got expected:want) passed",
		`strings.HasPrefix(got, "a") }`:  "prefix(got expected:a) passed",
		`strings.EqualFold(got, "a") }`:  "equal ignores_case(got expected:a) passed",
	} {
		tree, err := syntax.Parse("x.go", st.Surface(t, "go"), []byte(around+source))
		if err != nil {
			t.Fatal(err)
		}
		e, ok := Read(Context{Program: given{names: names}, Set: frameworks.Builtin()}, firstCall(tree.Root()))
		if !ok || len(e.Steps) != 1 {
			t.Errorf("%s: got %+v", source, e)
		} else if got := check(e.Steps[0]) + " " + e.Value.Is; got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
}

// TestDoubleRows checks what the rows say of a double, link by link.
func TestDoubleRows(t *testing.T) {
	t.Parallel()
	names := map[string][]string{
		"jest":    {"@jest/globals", "jest"},
		"vi":      {"vitest", "vi"},
		"sinon":   {"sinon"},
		"sandbox": {"sinon", "default"},
	}
	for source, want := range map[string]string{
		`jest.fn()`:                                    "double original:not_called",
		`jest.fn(f)`:                                   "double original:not_called sets:implementation=f",
		`jest.fn().mockReturnValue(3)`:                 "double original:not_called, double sets:value=3",
		`jest.fn().mockResolvedValue(3)`:               "double original:not_called, double settles:value sets:value=3",
		`jest.spyOn(shop, "price")`:                    "double shop.price during:open original:called",
		`jest.spyOn(shop, "price", "get")`:             "?",
		`jest.spyOn(shop, "price").mockReturnValue(3)`: "double shop.price during:open original:called, double sets:value=3",
		`jest.restoreAllMocks()`:                       "double ends:all",
		`jest.mock("./shop")`:                          "double ./shop during:test",
		`vi.mock("./shop", {spy: true})`:               "double ./shop during:test original:called",
		`vi.mock("./shop", {spy: false})`:              "double ./shop during:test",
		`vi.spyOn(shop, "price").mockRestore()`:        "double shop.price during:open original:called, double ends:this",
		`sinon.stub(shop, "price")`:                    "double shop.price during:open original:not_called",
		`sinon.stub(shop, "price").callThrough()`:      "double shop.price during:open original:not_called, double original:called",
		`sinon.spy(shop, "price")`:                     "double shop.price during:open original:called",
		`jest.fn().mockReset()`:                        "double original:not_called, ?",
		`sinon.stub().rejects(e)`:                      "double original:not_called, double settles:failure sets:value=e",
		`sinon.stub(shop)`:                             "?",
		`sandbox.fake.returns(3)`:                      "double original:not_called sets:value=3",
		`sandbox.stub().onFirstCall().returns(3)`:      "double original:not_called, ?",
	} {
		tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: given{names: names}, Set: frameworks.Builtin()}
		if got := told(in, firstCall(tree.Root())); got != want {
			t.Errorf("%s:\ngot  %s\nwant %s", source, got, want)
		}
	}
}

func told(in Context, n syntax.Node) string {
	e, ok := Read(in, n)
	if !ok {
		return "nothing"
	}
	var out []string
	for _, s := range e.Steps {
		part := s.Row.Effect
		if r := s.Replaces; r.Path.Valid() {
			part += " " + shown(r.Path)
		} else if r.Object.Valid() {
			part += " " + shown(r.Object) + "." + shown(r.Member)
		}
		for _, field := range [][2]string{{"during", s.Row.During}, {"original", s.Row.Original}, {"ends", s.Row.Ends}, {"settles", s.Row.Settles}, {"sets", s.Row.Sets}} {
			if field[1] != "" {
				part += " " + field[0] + ":" + field[1]
			}
		}
		if s.Row.Sets != "" && len(s.Operands) == 1 {
			part += "=" + shown(s.Operands[0].Node)
		}
		out = append(out, part)
	}
	for range e.Gaps {
		out = append(out, "?")
	}
	return strings.Join(out, ", ")
}
