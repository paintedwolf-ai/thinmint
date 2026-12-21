package graph

import (
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// SurfaceInfo describes a registered language surface for capability
// reporting and tooling.
type SurfaceInfo struct {
	Name             string
	DisplayName      string
	Extensions       []string
	DefaultFramework string
	Capabilities     map[string]CapabilityStatus
}

// adapterFlags groups boolean semantic properties of a language surface.
type adapterFlags struct {
	packageScoped       bool // top-level loss reaches sibling files in the same package
	localImportsOnly    bool // imports are package paths rather than file-relative bindings
	inlineTests         bool // test declarations live in production files
	functionScopedBind  bool // assignments have function scope rather than block scope
	rangeSingleVarIsKey bool // single-variable range loop binds index/key, not item
	hasAddressOf        bool // unary '&' takes storage address
	hasSharedRef        bool // unary '&' forms a shared reference shape
	hasPathParent       bool // member ".parent" denotes parent directory
	rawBacktickStrings  bool // backtick literals are raw strings without escapes
	unwrapCast          bool // unwrap type-cast/satisfies expressions
	skipDirectCall      bool // skip receiver/global/member table dispatch in source.call
	subtestInBlock      bool // subtest call_expressions inside statement blocks inherit setup
	numberCardinality   bool // integer literal is a valid loop iteration bound
	receiverMethods     bool // resolves methods on locally constructed project receivers
	expectedFailures    bool // lowers root failure types into broad expected-failure checks
	settlement          bool // models detached execution and unsettled checks
	bareZeroArgCalls    bool // bare identifier or member access invokes zero-arg methods rather than returning callable references
}

// moduleHooks groups optional module indexing, discovery, and test-scoping hooks.
type moduleHooks struct {
	frameworkLabels func(s source, root *node, add func(string))
	ignoreLoss      func(n *node) bool
	indexModule     func(idx *Index, s source, root *node, m *module)
	initBuilder     func(b *builder, root *node)
	declHead        func(s source, n *node) int
	enrichUnit      func(b *builder, u *unit, n, body *node)
	prepareTest     func(b *builder, u *unit, n, body *node, setup *[]event)
	declaredRows    func(b *builder, u *unit, n, body *node) (DeclaredRows, bool)
	setupScope      func(b *builder, u *unit, n, body *node) SetupScope
	titleUses       func(s source, u *unit, args *node)
	enterScope      func(b *builder, body *node)
	leaveScope      func(b *builder, prev map[string]bool)
	postLowerTest   func(b *builder, u *unit, n *node, setup *[]event, bodyEvents []event) []event
	implicitReturn  func(b *builder, n, body *node) *node
	collectionDecl  func(s source, stmt *node, add func(id, value *node, ok bool))
}

// loweringHooks groups optional statement and expression lowering hooks.
type loweringHooks struct {
	tableLoop                  func(b *builder, n *node, u *unit, setup []event) bool
	capturedFailure            func(b *builder, n *node) (event, bool)
	lowerIfGuard               func(b *builder, u *unit, init, cond, cons, alt *node, sub func(*node) []event, add func(event)) bool
	lowerIfCond                func(b *builder, u *unit, cond *node, add func(event), other *[]event)
	loopParts                  func(b *builder, n *node) (left, right *node)
	enrichLoopInput            func(b *builder, n, right *node, input *term)
	loopIteratesItems          func(s source, n *node) bool
	importedCall               func(b *builder, u *unit, n *node, name string, at Span) ([]event, bool)
	lowerBlock                 func(b *builder, u *unit, n *node, depth int) ([]event, bool)
	lowerCall                  func(b *builder, u *unit, n *node, add func(event)) bool
	catchClause                func(s source, n *node) (param string, broad bool)
	mockAssignment             func(b *builder, left, right, fn *node, args []*node, at Span) (event, bool)
	mockCall                   func(b *builder, n, fn *node) (event, bool)
	isPatternLiteral           func(n *node) bool
	pathIdent                  func(raw string) bool
	isSliceSubscript           func(n *node) bool
	ternaryPath                func(s source, n *node, d int) (term, bool)
	binaryPath                 func(s source, n *node, d int) (term, bool)
	sliceExpr                  func(s source, n *node, d int) (term, bool)
	normalizeCall              func(s source, n, fn *node, t *term, d int)
	normalizeMember            func(s source, n *node, t *term)
	stdType                    func(s source, n *node, raw string) StdKind
	predicateCall              func(s source, n *node, v term, neg bool) (event, bool)
	textBoundary               func(v term, neg bool) (event, bool)
	projectedType              func(s source, x, y *node, negative bool) (event, bool)
	quantifier                 func(s source, n, fn *node) (mode string, input, predicate *node)
	enrichQuantifierCollection func(s source, n *node, col *term)
	shadowedQuantifier         func(f *frame, name string) bool
	membershipProbe            func(s source, body *node, arg string) *probe
	conditionalExpr            func(s source, body *node) (cond, yes, no, expr *node)
}

// valueSemanticsHooks groups optional frame and value-resolution hooks.
type valueSemanticsHooks struct {
	callTarget            func(f *frame, v *Value) *unit
	globalKey             func(p *program, u *unit, name string) string
	isReversible          func(v *Value) bool
	onCallValue           func(f *frame, v *Value, x term)
	onCallOp              func(f *frame, v *Value, o *Operation)
	classifyValue         func(f *frame, v *Value, x term)
	isBuiltinShadowed     func(f *frame, name string) bool
	validSizeReceiver     func(v, target *Value) bool
	isTextView            func(f *frame, v *Value) bool
	validateCheck         func(f *frame, e event) (reason string, invalid bool)
	collectionCardinality func(v *Value) (cardinality, bool)
	callCardinality       func(v *Value) (cardinality, bool)
}

// adapter encapsulates all language-specific structure for one surface:
// grammar, file rules, node vocabulary, import resolution, declaration shapes,
// and binding evidence for framework tables. Adapters never assign severity,
// name rules, or emit findings.
type adapter struct {
	// Required identity and parsing capabilities.
	name             string
	displayName      string
	extensions       []string
	testFile         func(path, stem string) bool
	grammar          func() unsafe.Pointer
	defaultFramework string
	capabilities     map[string]CapabilityStatus

	// Required structural hooks.
	params     func(s source, n *node) []string
	function   func(s source, n *node) (name string, body *node, test bool)
	imports    func(s source, root *node) map[string]string
	resolveDef func(p *program, caller *unit, name string) *unit
	sizeOf     func(v *Value) *Value
	messageOf  func(v, source *Value) bool

	adapterFlags
	moduleHooks
	loweringHooks
	valueSemanticsHooks
}

var (
	adapters          = map[string]*adapter{}
	extensionAdapters = map[string]*adapter{}
	adapterOrder      []*adapter
)

func init() {
	for _, a := range []*adapter{
		goAdapter(),
		pythonAdapter(),
		jsAdapter(),
		tsAdapter(),
		tsxAdapter(),
		rustAdapter(),
		javaAdapter(),
		kotlinAdapter(),
		csharpAdapter(),
		rubyAdapter(),
		phpAdapter(),
		swiftAdapter(),
		cppAdapter(),
	} {
		registerAdapter(a)
	}
}

func validateAdapter(a *adapter) error {
	if a == nil {
		return fmt.Errorf("adapter <nil>: missing adapter value")
	}
	surface := a.name
	if surface == "" {
		return fmt.Errorf("adapter <unnamed>: missing required capability \"name\"")
	}
	missing := func(cap string) error {
		return fmt.Errorf("adapter %q: missing required capability %q", surface, cap)
	}
	if a.displayName == "" {
		return missing("displayName")
	}
	if len(a.extensions) == 0 {
		return missing("extensions")
	}
	for _, ext := range a.extensions {
		if ext == "" || strings.HasPrefix(ext, ".") {
			return fmt.Errorf("adapter %q: invalid extension %q in capability \"extensions\"", surface, ext)
		}
	}
	if a.testFile == nil {
		return missing("testFile")
	}
	if a.grammar == nil {
		return missing("grammar")
	}
	if a.defaultFramework == "" {
		return missing("defaultFramework")
	}
	if a.params == nil {
		return missing("params")
	}
	if a.function == nil {
		return missing("function")
	}
	if a.imports == nil {
		return missing("imports")
	}
	if a.resolveDef == nil {
		return missing("resolveDef")
	}
	if a.sizeOf == nil {
		return missing("sizeOf")
	}
	if a.messageOf == nil {
		return missing("messageOf")
	}
	if a.capabilities == nil {
		return missing("capabilities")
	}
	for _, cap := range adapterCapabilities {
		st, ok := a.capabilities[cap.ID]
		if !ok {
			return fmt.Errorf("adapter %q: missing capability status for %q", surface, cap.ID)
		}
		if !st.Supported && strings.TrimSpace(st.Reason) == "" {
			return fmt.Errorf("adapter %q: unsupported capability %q has empty reason", surface, cap.ID)
		}
		if st.Supported && strings.TrimSpace(st.Reason) != "" {
			return fmt.Errorf("adapter %q: supported capability %q must not carry an unsupported reason", surface, cap.ID)
		}
	}
	for id := range a.capabilities {
		if !knownAdapterCapability(id) {
			return fmt.Errorf("adapter %q: unknown capability %q", surface, id)
		}
	}
	return nil
}

func registerAdapter(a *adapter) {
	if err := validateAdapter(a); err != nil {
		panic(err.Error())
	}
	if _, exists := adapters[a.name]; exists {
		panic(fmt.Sprintf("adapter %q: duplicate surface registration", a.name))
	}
	for _, ext := range a.extensions {
		if prev, exists := extensionAdapters[ext]; exists {
			panic(fmt.Sprintf("adapter %q: extension %q already registered by %q", a.name, ext, prev.name))
		}
	}
	adapters[a.name] = a
	for _, ext := range a.extensions {
		extensionAdapters[ext] = a
	}
	adapterOrder = append(adapterOrder, a)
}

func adapterFor(lang string) *adapter {
	return adapters[lang]
}

func adapterForPath(path string) *adapter {
	ext := strings.TrimPrefix(filepath.Ext(path), ".")
	return extensionAdapters[ext]
}

// Surfaces returns read-only metadata for every registered language surface
// in registration order, deriving convention capabilities from built-in tables.
func Surfaces() []SurfaceInfo {
	return SurfacesWith(nil)
}

// SurfacesWith returns read-only metadata for every registered language surface
// with convention capabilities derived from adapters and conventions.
func SurfacesWith(conventions *fw.Set) []SurfaceInfo {
	if conventions == nil {
		conventions = fw.Builtin()
	}
	out := make([]SurfaceInfo, 0, len(adapterOrder))
	for _, a := range adapterOrder {
		caps := maps.Clone(a.capabilities)
		for k, v := range deriveCapabilities(a, conventions) {
			caps[k] = v
		}
		out = append(out, SurfaceInfo{
			Name:             a.name,
			DisplayName:      a.displayName,
			Extensions:       slices.Clone(a.extensions),
			DefaultFramework: a.defaultFramework,
			Capabilities:     caps,
		})
	}
	return out
}
