package graph

import (
	"slices"
	"strings"
)

// SizeOf models proven standard size projections, keeping the original binding.
// Builtin size functions (when unshadowed) and member/method size projections
// on receivers with positive standard collection/text identity return the
// underlying binding. Custom methods and unresolved receivers return nil.
func SizeOf(v *Value) *Value {
	if v == nil || v.Unknown || v.Origin != nil && v.Origin.Target != "" {
		return nil
	}
	if v.SizeKind != SizeStandard {
		return nil
	}
	if ad := adapterForPath(v.Path); ad != nil {
		return ad.sizeOf(v)
	}
	return nil
}

func (f *frame) isShadowedIdent(name string) bool {
	if name == "" {
		return false
	}
	if slices.Contains(f.u.params, name) || f.vars[name] != nil {
		return true
	}
	if file, ok := f.p.files[f.u.Path]; ok && file.imports[name] != "" {
		return true
	}
	return false
}

func (f *frame) classifyValueSemantics(v *Value, x term) {
	if v == nil || v.Unknown {
		return
	}
	lang := f.u.lang
	switch lang {
	case "py":
		f.classifyPythonLookup(v, x)
	case "js", "ts", "tsx":
		f.classifyWebLookup(v, x)
	}
	f.classifySize(v, x)
}

func (f *frame) classifyPythonLookup(v *Value, x term) {
	if v.Kind != "call" {
		return
	}
	if v.Name == "dict" && (v.Origin == nil || v.Origin.Target == "") && !f.isShadowedIdent("dict") {
		v.ShapeKind = MappingLiteral
		return
	}
	if !strings.HasSuffix(v.Name, ".get") || len(v.Args) != 1 {
		return
	}
	if v.Origin != nil && v.Origin.Target != "" {
		v.LookupKind = LookupNone
		return
	}
	if v.Name == "os.environ.get" && !slices.Contains(f.u.params, "os") && f.vars["os"] == nil {
		if file, ok := f.p.files[f.u.Path]; ok && file.pyImports["os"] == "os" {
			v.LookupKind = LookupNullable
			return
		}
		v.LookupKind = LookupUnknown
		return
	}
	var recv *Value
	if x.receiver != "" && v.Name == x.receiver+".get" {
		recv = f.vars[x.receiver]
	} else if len(v.Deps) == 2 {
		recv = v.Deps[1]
	}
	if recv == nil {
		v.LookupKind = LookupUnknown
		return
	}
	if recv.ShapeKind == MappingLiteral {
		v.LookupKind = LookupNullable
		return
	}
	if recv.Constructed != "" {
		v.LookupKind = LookupNone
		return
	}
	v.LookupKind = LookupUnknown
}

func (f *frame) classifyWebLookup(v *Value, x term) {
	// Track proven DOM element roots from global unshadowed document or Testing Library render.
	if v.Kind == "member" && (v.Raw == "document.body" || v.Raw == "document.documentElement") && !f.isShadowedIdent("document") {
		v.Type = "dom"
		return
	}
	if v.Kind != "call" {
		return
	}
	if (v.Origin == nil || v.Origin.Target == "") && !f.isShadowedIdent("document") {
		switch v.Name {
		case "document.createElement", "document.createElementNS", "document.querySelector", "document.getElementById", "document.body.querySelector", "document.documentElement.querySelector":
			v.Type = "dom"
		}
	}
	var method string
	for _, m := range []string{".querySelector", ".getElementById", ".closest", ".getAttribute"} {
		if strings.HasSuffix(v.Name, m) {
			method = m
			break
		}
	}
	if method == "" || len(v.Args) != 1 {
		return
	}
	if v.Origin != nil && v.Origin.Target != "" {
		v.LookupKind = LookupNone
		return
	}
	if (v.Name == "document.querySelector" || v.Name == "document.getElementById" || v.Name == "document.body.querySelector" || v.Name == "document.documentElement.querySelector") && !f.isShadowedIdent("document") {
		v.LookupKind = LookupNullable
		return
	}
	var recv *Value
	if x.receiver != "" && strings.HasPrefix(v.Name, x.receiver+".") {
		recv = f.vars[x.receiver]
	} else if len(v.Deps) == 2 {
		recv = v.Deps[1]
	}
	if recv == nil {
		v.LookupKind = LookupUnknown
		return
	}
	if recv.Type == "dom" {
		v.LookupKind = LookupNullable
		return
	}
	if recv.Constructed != "" {
		v.LookupKind = LookupNone
		return
	}
	v.LookupKind = LookupUnknown
}

func (f *frame) classifySize(v *Value, _ term) {
	ad := adapterFor(f.u.lang)
	if ad == nil || ad.sizeOf == nil {
		return
	}
	target := ad.sizeOf(v)
	if target == nil {
		return
	}
	if v.Origin != nil && v.Origin.Target != "" {
		v.SizeKind = SizeNone
		return
	}
	// Builtin free-function size projections (Go/Python len, PHP count/sizeof/strlen).
	if v.Kind == "call" && !v.MemberCall && !strings.HasPrefix(v.Name, ".") {
		if f.isShadowedIdent(v.Name) {
			v.SizeKind = SizeUnknown
			return
		}
		v.SizeKind = SizeStandard
		return
	}
	// Member/method size projections require positive standard collection/text identity.
	if isStandardCollectionOrText(f.u.lang, target) {
		v.SizeKind = SizeStandard
		return
	}
	if target.Constructed != "" {
		v.SizeKind = SizeNone
		return
	}
	v.SizeKind = SizeUnknown
}

func isStandardCollectionOrText(lang string, recv *Value) bool {
	if recv == nil || recv.Unknown {
		return false
	}
	if recv.Kind == "collection" || recv.Kind == "text" {
		return true
	}
	if recv.Type == "collection" || recv.Type == "text" || recv.Type == "array" {
		return true
	}
	if recv.ShapeKind == SequenceLiteral || recv.ShapeKind == MappingLiteral {
		return true
	}
	if recv.Constructed != "" && (isStandardCollectionType(lang, recv.Constructed) || isStandardTextType(lang, recv.Constructed)) {
		return true
	}
	if recv.Kind == "call" && (recv.Origin == nil || recv.Origin.Target == "") && isStandardCollectionFactory(lang, recv.Name) {
		return true
	}
	return false
}

func isStandardTextType(lang, raw string) bool {
	t := strings.TrimSpace(strings.TrimPrefix(raw, "&"))
	t = strings.TrimPrefix(t, "mut ")
	t = strings.TrimSpace(t)
	if t == "" {
		return false
	}
	switch lang {
	case "java", "kt":
		return t == "String" || t == "java.lang.String" || t == "StringBuilder" || t == "StringBuffer" || t == "CharSequence"
	case "cs":
		return t == "string" || t == "String" || t == "System.String" || t == "StringBuilder"
	case "rs":
		return t == "str" || t == "String" || t == "std::string::String"
	case "js", "ts", "tsx":
		return t == "string" || t == "String"
	case "swift":
		return t == "String" || t == "Substring"
	case "cpp":
		return t == "string" || t == "std::string" || t == "string_view" || t == "std::string_view"
	case "rb":
		return t == "String"
	case "go", "py":
		return t == "string" || t == "str"
	}
	return false
}

func isStandardCollectionType(lang, raw string) bool {
	t := strings.TrimSpace(raw)
	if t == "" {
		return false
	}
	if strings.HasSuffix(t, "[]") {
		return true
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		return true
	}
	if strings.HasPrefix(t, "&[") && strings.HasSuffix(t, "]") {
		return true
	}
	base := stripTypeGenerics(t)
	if idx := strings.LastIndex(base, "."); idx >= 0 {
		base = base[idx+1:]
	}
	switch lang {
	case "java":
		switch base {
		case "List", "ArrayList", "LinkedList", "CopyOnWriteArrayList",
			"Set", "HashSet", "LinkedHashSet", "TreeSet", "EnumSet",
			"Map", "HashMap", "LinkedHashMap", "TreeMap", "ConcurrentHashMap",
			"Collection", "Queue", "Deque", "ArrayDeque", "PriorityQueue", "Stack", "Vector":
			return true
		}
	case "kt":
		switch base {
		case "List", "MutableList", "ArrayList", "Set", "MutableSet", "HashSet",
			"Map", "MutableMap", "HashMap", "Collection", "MutableCollection",
			"Array", "IntArray", "LongArray", "ByteArray", "CharArray", "DoubleArray", "FloatArray", "BooleanArray", "ArrayDeque":
			return true
		}
	case "cs":
		switch base {
		case "List", "HashSet", "SortedSet", "Dictionary", "SortedDictionary", "ConcurrentDictionary",
			"Queue", "Stack", "LinkedList", "Collection", "ObservableCollection", "Array",
			"IList", "ISet", "IDictionary", "ICollection", "IReadOnlyList", "IReadOnlyCollection", "IReadOnlyDictionary", "IReadOnlySet":
			return true
		}
	case "rs":
		base = strings.TrimPrefix(base, "std::collections::")
		base = strings.TrimPrefix(base, "std::vec::")
		switch base {
		case "Vec", "VecDeque", "LinkedList", "HashMap", "BTreeMap", "HashSet", "BTreeSet", "BinaryHeap":
			return true
		}
	case "js", "ts", "tsx":
		switch base {
		case "Array", "ReadonlyArray", "Int8Array", "Uint8Array", "Uint8ClampedArray",
			"Int16Array", "Uint16Array", "Int32Array", "Uint32Array", "Float32Array", "Float64Array",
			"BigInt64Array", "BigUint64Array", "Buffer", "Map", "Set":
			return true
		}
	case "rb":
		switch base {
		case "Array", "Hash", "Set":
			return true
		}
	case "swift":
		switch base {
		case "Array", "Dictionary", "Set", "ContiguousArray", "ArraySlice", "Data":
			return true
		}
	case "cpp":
		base = strings.TrimPrefix(base, "std::")
		switch base {
		case "vector", "array", "list", "deque", "set", "multiset", "unordered_set",
			"map", "multimap", "unordered_map", "span":
			return true
		}
	}
	return false
}

func isStandardCollectionFactory(lang, name string) bool {
	switch lang {
	case "java":
		switch name {
		case "List.of", "List.copyOf", "Set.of", "Set.copyOf", "Map.of", "Map.copyOf",
			"Arrays.asList", "Collections.emptyList", "Collections.emptySet", "Collections.emptyMap",
			"Collections.singletonList", "Collections.singleton", "Collections.singletonMap",
			"String.valueOf", "String.format", "String.join":
			return true
		}
	case "kt":
		switch name {
		case "listOf", "mutableListOf", "arrayListOf", "emptyList",
			"setOf", "mutableSetOf", "hashSetOf", "emptySet",
			"mapOf", "mutableMapOf", "hashMapOf", "emptyMap",
			"arrayOf", "intArrayOf", "longArrayOf", "byteArrayOf":
			return true
		}
	case "rs":
		return name == "vec!" || name == "Vec::new" || name == "Vec::with_capacity" || name == "String::from" || name == "String::new"
	case "js", "ts", "tsx":
		switch name {
		case "Array", "Array.from", "Array.of", "Object.keys", "Object.values", "Object.entries", "Buffer.from", "String":
			return true
		}
	}
	return false
}
