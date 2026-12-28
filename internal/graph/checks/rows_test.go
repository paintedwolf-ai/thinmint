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
type supplied struct {
	fake
	names map[string][]string
}

func (g supplied) Identity(n syntax.Node) resolve.Identity {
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
func readRows(t *testing.T, surface string, names map[string][]string, cases map[string]rowCase) {
	t.Helper()
	for name, c := range cases {
		tree, err := syntax.Parse("x."+surface, st.Surface(t, surface), []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: supplied{names: names}, Set: frameworks.Builtin()}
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
		"jest":      {"@jest/globals", "expect"},
		"vitest":    {"vitest", "expect"},
		"chai":      {"chai", "expect"},
		"page":      {"@playwright/test", "expect"},
		"types":     {"vitest", "expectTypeOf"},
		"TypeError": {"globalThis", "TypeError"},
		"expect":    {"", "expect"},
	}
	cases := map[string]rowCase{
		"identity":                  {`jest(x).toBe(3)`, "identity same_value(x expected:3)"},
		"negated":                   {`jest(x).not.toBe(3)`, "nonidentity same_value(x expected:3)"},
		"too many arguments":        {`jest(x).toBe(3, "why")`, "identity same_value(x expected:3)?"},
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
		"throws a message":          {`jest(f).toThrow("a")`, "contains must_fail(f expected:a)"},
		"throws a pattern":          {`jest(f).toThrow(/a/)`, "pattern must_fail(f expected:/a/)"},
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
		"vitest identity":           {`vitest(x).toBe(3)`, "identity same_value(x expected:3)"},
		"vitest message":            {`vitest(x, "why").toBe(3)`, "identity same_value(x expected:3)"},
		"vitest soft":               {`vitest.soft(x).toBe(3)`, "identity same_value(x expected:3)"},
		"vitest chai link":          {`vitest(x).to.equal(3)`, "equal(x expected:3)"},
		"one of":                    {`vitest(x).toBeOneOf(y)`, "contains deep ignores_absent(y expected:x)"},
		"poll":                      {`vitest.poll(f).toBe(3)`, "?"},
		"chai equal":                {`chai(x).to.equal(3)`, "equal(x expected:3)"},
		"chai deep equal":           {`chai(x).to.deep.equal(3)`, "equal deep same_type(x expected:3)"},
		"chai not deep equal":       {`chai(x).to.not.deep.equal(3)`, "not_equal deep same_type(x expected:3)"},
		"chai true":                 {`chai(x).to.be.true`, "identity(x expected:true)"},
		"chai empty":                {`chai(x).to.be.empty`, "empty(x)"},
		"no check":                  {`chai(x).to.be`, ""},
		"chai type":                 {`chai(x).to.be.a("string")`, "equal(x expected:string)"},
		"chai include":              {`chai(x).to.include("a")`, "contains(x expected:a)"},
		"chai include something":    {`chai(x).to.include(y)`, "(x expected:y)?"},
		"chai members":              {`chai(x).to.have.members(y)`, "equal ignores_order(x expected:y)"},
		"chai include members":      {`chai(x).to.include.members(y)`, "superset(x expected:y)"},
		"chai include deep members": {`chai(x).to.include.deep.members(y)`, "superset deep(x expected:y)"},
		"chai size":                 {`chai(x).to.have.length(3)`, "equal(x expected:3)"},
		"chai size above":           {`chai(x).to.have.length.above(3)`, "gt(x bound:3)"},
		"chai nested":               {`chai(x).to.have.nested.property("a.b")`, "has_key(x key:a.b)"},
		"chai deep key":             {`chai(x).to.have.deep.property("a", y)`, "has_key deep(x key:a expected:y)"},
		"chai ordered":              {`chai(x).to.have.ordered.members(y)`, "equal in_order(x expected:y)"},
		"chai deep ordered":         {`chai(x).to.have.deep.ordered.members(y)`, "equal deep in_order(x expected:y)"},
		"chai throws":               {`chai(f).to.throw(TypeError, "a")`, "contains must_fail(f failure:TypeError expected:a)"},
		"chai message":              {`chai(x, "why").to.equal(3)`, "equal(x expected:3)"},
		"in the document":           {`jest(x).toBeInTheDocument()`, "predicate(x)"},
		"text of an element":        {`jest(x).toHaveTextContent("a")`, "contains normalized(x expected:a)"},
		"attribute of an element":   {`jest(x).toHaveAttribute("a")`, "(x item:a)?"},
		"snapshot":                  {`jest(x).toMatchSnapshot()`, "snapshot(x)"},
		"settled":                   {`jest(x).resolves.toBe(3)`, "identity same_value(x expected:3)"},
		"playwright soft":           {`page.soft(x).toBeVisible()`, "predicate(x)"},
		"playwright passes":         {`page(f).toPass({timeout: 5})`, "holds_checks(f limit:5)"},
		"chai two flags":            {`chai(x).to.have.deep.nested.property("a", y)`, "?"},
		"playwright text":           {`page(x).toHaveText("a")`, "equal normalized(x expected:a)"},
		"playwright timeout":        {`page(x).toHaveText("a", {timeout: 5})`, "equal normalized(x expected:a limit:5)"},
		"playwright ignoring case":  {`page(x).toHaveText("a", {ignoreCase: true})`, "equal normalized(x expected:a)?"},
		"playwright visible":        {`page(x).toBeVisible()`, "predicate(x)"},
		"playwright not visible":    {`page(x).toBeVisible({visible: false})`, "predicate(x)?"},
		"type":                      {`types(x).toEqualTypeOf(y)`, "type(x expected:y)"},
	}
	for _, surface := range []string{"js", "ts", "tsx"} {
		readRows(t, surface, names, cases)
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
		"util":     {"node:util"},
		"context":  {"node:test", "TestContext", "assert"},
		"vi":       {"vitest", "vi"},
		"console":  {"", "console"},
		"screen":   {"@testing-library/react", "screen"},
		"wait":     {"@testing-library/react", "waitFor"},
	}
	cases := map[string]rowCase{
		"loose":              {`node.equal(x, 3)`, "equal loose(x expected:3)"},
		"strict name":        {`node.strictEqual(x, 3)`, "identity(x expected:3)"},
		"strict mode":        {`strict.equal(x, 3)`, "identity(x expected:3)"},
		"strict member":      {`node.strict.equal(x, 3, "why")`, "identity(x expected:3 message:why)"},
		"partial":            {`node.partialDeepStrictEqual(x, y)`, "superset deep partial in_order same_type(x expected:y)"},
		"throws a pattern":   {`node.throws(f, /a/)`, "pattern must_fail(f expected:/a/)"},
		"throws, message":    {`node.throws(f, "why")`, "must_fail(f message:why)"},
		"chai loose":         {`chai.equal(x, 3)`, "equal loose(x expected:3)"},
		"chai strict":        {`chai.strictEqual(x, 3)`, "equal same_type(x expected:3)"},
		"chai unequal":       {`chai.notStrictEqual(x, 3)`, "not_equal same_type(x expected:3)"},
		"chai not true":      {`chai.isNotTrue(x)`, "nonidentity(x expected:true)"},
		"chai one of":        {`chai.oneOf(x, y)`, "contains(y expected:x)"},
		"chai include":       {`chai.include(x, "a")`, "contains(x expected:a)"},
		"chai not include":   {`chai.notInclude(x, "a")`, "excludes(x expected:a)"},
		"chai no row":        {`chai.hasNoSuchCheck(x, y)`, "nothing"},
		"tape":               {`tape.equal(x, 3)`, "identity(x expected:3)"},
		"tape alias":         {`tape.is(x, 3, "why")`, "identity(x expected:3 message:why)"},
		"tape loose":         {`tape.looseEqual(x, 3)`, "equal loose(x expected:3)"},
		"tape plan":          {`tape.plan(2)`, "(- count:2)"},
		"tape end":           {`tape.end()`, "(-)"},
		"sinon exactly":      {`sinon.assert.calledWithExactly(f, 3)`, "interaction deep(f item:3)"},
		"sinon any":          {`sinon.assert.calledWithExactly(f, sinon.match.any)`, "interaction deep(f item:{})"},
		"sinon prefix":       {`sinon.assert.calledWith(f, 3)`, "(f item:3)?"},
		"sinon order":        {`sinon.assert.callOrder(f, y)`, "(- item:f item:y)?"},
		"sinon verify":       {`sinon.verifyAndRestore()`, "(-)?"},
		"default import":     {`fallback.equal(x, 3)`, "equal loose(x expected:3)"},
		"in a test context":  {`context.strictEqual(x, 3)`, "identity(x expected:3)"},
		"comparison":         {`util.isDeepStrictEqual(x, 3)`, ""},
		"vitest waits":       {`vi.waitFor(f, 500)`, "holds_checks(f limit:500)"},
		"logs":               {`console.log(x)`, ""},
		"tape failure":       {`tape.throws(f, /a/, "why")`, "pattern must_fail(f expected:/a/ message:why)"},
		"found":              {`screen.getByText("a")`, "predicate(- item:a)"},
		"not found is null":  {`screen.queryByText("a")`, ""},
		"waits":              {`wait(f)`, "holds_checks(f)"},
		"waits a time":       {`wait(f, {timeout: 5})`, "holds_checks(f limit:5)"},
		"waits for mutation": {`wait(f, {container: x})`, "holds_checks(f)?"},
	}
	for _, surface := range []string{"js", "ts", "tsx"} {
		readRows(t, surface, names, cases)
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
		"runner":  {"", "jest"},
	}
	for source, want := range map[string]string{
		`jest.fn()`:                                    "double original:not_called",
		`runner.fn()`:                                  "double original:not_called",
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
		`vi.spyOn(shop, "price").mockRestore()`:        "double shop.price during:open original:called, double ends:this sets:implementation clears",
		`sinon.stub(shop, "price")`:                    "double shop.price during:open original:not_called",
		`sinon.stub(shop, "price").callThrough()`:      "double shop.price during:open original:not_called, double original:called",
		`sinon.spy(shop, "price")`:                     "double shop.price during:open original:called",
		`jest.fn().mockReset()`:                        "double original:not_called, step sets:implementation clears",
		`sinon.stub().rejects(e)`:                      "double original:not_called, double settles:failure sets:value=e",
		`sinon.mock(shop).expects("price").once()`:     "step, check",
		`sinon.mock(shop).verify()`:                    "step, verify",
		`sinon.stub().getCall(0).calledWith(3)`:        "double original:not_called, step, comparison",
		`sinon.stub(shop)`:                             "?",
		`sandbox.fake.returns(3)`:                      "double original:not_called sets:value=3",
		`sandbox.stub().onFirstCall().returns(3)`:      "double original:not_called, ?",
	} {
		tree, err := syntax.Parse("x.ts", st.Surface(t, "ts"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		in := Context{Program: supplied{names: names}, Set: frameworks.Builtin()}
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
		if s.Row.Once {
			part += " once"
		}
		if s.Row.Clears {
			part += " clears"
		}
		out = append(out, part)
	}
	for range e.Gaps {
		out = append(out, "?")
	}
	if is := e.Value.Is; is == "record" || is == "given" {
		out = append(out, is)
	}
	return strings.Join(out, ", ")
}

// TestEveryCheckOfSinonHasARow lists the assertions of Sinon 22.1.0 in
// src/sinon/assert.js, and what proxy.js and proxy-call.js ask of a double and of
// one call. Without a row, a check would be read as a member that does nothing.
func TestEveryCheckOfSinonHasARow(t *testing.T) {
	t.Parallel()
	set := frameworks.Builtin()
	shared := strings.Fields("calledOn calledWith calledWithExactly calledWithMatch calledWithNew threw")
	always := strings.Fields("called notCalled calledOnce calledTwice calledThrice calledOnceWith calledOnceWithExactly calledOnceWithMatch " +
		"alwaysCalledOn alwaysCalledWith alwaysCalledWithExactly alwaysCalledWithMatch alwaysCalledWithNew alwaysThrew neverCalledWith neverCalledWithMatch")
	order := strings.Fields("calledBefore calledAfter calledImmediatelyBefore calledImmediatelyAfter returned")
	for _, name := range slices.Concat(shared, always, []string{"callCount", "callOrder", "match"}) {
		m, _ := set.Row("ts", resolve.Identity{Outcome: resolve.External, Module: "sinon", Members: []string{"assert", name}})
		if row, _ := m.Check(frameworks.Call{}); row == nil || row.Effect != "check" {
			t.Errorf("assert.%s has no row that is a check", name)
		}
	}
	for chain, names := range map[string][]string{
		"sinon-double": slices.Concat(shared, always, order, []string{"alwaysReturned"}),
		"sinon-call":   slices.Concat(shared, order, []string{"notCalledWith", "notCalledWithMatch"}),
	} {
		for _, name := range names {
			m, _ := set.Link("ts", chain, name)
			if row, _ := m.Check(frameworks.Call{}); row == nil || row.Effect != "comparison" {
				t.Errorf("%s of %s has no row that is a comparison", name, chain)
			}
		}
	}
}
