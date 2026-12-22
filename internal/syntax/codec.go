package syntax

import (
	"go/constant"
	"go/token"
	"math"
	"math/big"
	"strconv"
	"strings"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// literal is what a codec reads. Most need only the text.
type literal struct {
	text   string
	node   *ts.Node
	source []byte
}

// piece is decoded text, the name in a hole that the grammar left inside plain
// text, or a hole that it parsed.
type piece struct {
	text string
	hole bool
	node *ts.Node // or a node inside the literal, which is converted
	form string   // instead of the codec's, when the literal's prefix decides it

	number string // for a number, one of the values of the attribute number
	typ    string // the type that the source states, by its key in value.types
}

// describe adds what a number says besides its value.
func (p piece) describe(d *Draft) {
	for name, value := range map[Attr]string{AttrNumber: p.number, AttrType: p.typ} {
		if value != "" {
			d.Attrs[name] = value
		}
	}
}

// codec reads the literals of one form. It is false for text it cannot read.
type codec struct {
	form string
	read func(literal) ([]piece, bool)
}

// longestNumber limits the length of a number that is read. The time to read
// one grows faster than its length.
const longestNumber = 10000

func (c codec) decode(l literal) ([]piece, bool) {
	if c.form == "number" && len(l.text) > longestNumber {
		return []piece{{}}, false
	}
	return c.read(l)
}

var codecs = map[string]codec{
	"cpp_char":         {"number", cppChar},
	"cpp_name":         {"text", cppName},
	"cpp_number":       {"number", cppNumber},
	"cpp_path":         {"symbol", cppPath},
	"cpp_string":       {"text", cppString},
	"cpp_suffix":       {"text", cppSuffix},
	"cpp_type":         {"text", cppType},
	"csharp_number":    {"number", csharpNumber},
	"csharp_character": {"number", csharpCharacter},
	"swift_number":     {"number", swiftNumber},
	"swift_name":       {"text", swiftName},
	"swift_label":      {"text", swiftLabel},
	"swift_regex":      {"pattern", swiftRegex},
	"go_string":        {"text", goText},
	"go_raw":           {"text", goText},
	"go_rune":          {"number", goNumber},
	"go_number":        {"number", goNumber},
	"python_string":    {"text", pythonString},
	"python_number":    {"number", pythonNumber},
	"python_spec":      {"text", pythonSpec},
	"ruby_string":      {"text", rubyString},
	"ruby_symbol":      {"symbol", rubyString},
	"ruby_regex":       {"pattern", rubyRegex},
	"ruby_heredoc":     {"text", rubyHeredoc},
	"ruby_character":   {"text", rubyCharacter},
	"ruby_number":      {"number", rubyNumber},
	"php_string":       {"text", phpString},
	"php_heredoc":      {"text", phpHeredoc},
	"php_number":       {"number", phpNumber},
	"rust_char":        {"number", rustChar},
	"rust_name":        {"text", rustName},
	"rust_number":      {"number", rustNumber},
	"rust_text":        {"text", rustText},
	"java_number":      {"number", javaNumber},
	"java_text":        {"text", javaText},
	"java_character":   {"number", javaCharacter},
	"kotlin_text":      {"text", kotlinText},
	"kotlin_part":      {"text", kotlinPart},
	"kotlin_name":      {"text", kotlinName},
	"kotlin_label":     {"text", kotlinLabel},
	"kotlin_number":    {"number", kotlinNumber},
	"kotlin_character": {"number", kotlinCharacter},
	"swift_text":       {"text", swiftText},
	"swift_part":       {"text", swiftPart},
	"csharp_text":      {"text", csharpText},
	"csharp_part":      {"text", csharpPart},
	"csharp_name":      {"text", csharpName},
	"csharp_format":    {"text", csharpFormat},
	"js_string":        {"text", jsString},
	"js_template":      {"text", jsString},
	"js_text":          {"text", jsText},
	"js_name":          {"text", jsName},
	"js_number":        {"number", jsNumber},
	"js_regex":         {"pattern", jsRegex},
	"jsx_text":         {"text", jsxText},
	"jsx_string":       {"text", jsxString},
	"jsx_character":    {"text", jsxCharacter},
}

// IsCodec reports whether a table can name a codec to read a format text.
func IsCodec(name string) bool { return codecs[name].form == "text" }

func goText(l literal) ([]piece, bool) {
	s, err := strconv.Unquote(l.text)
	return []piece{{text: s}}, err == nil
}

// goNumber gives the exact value, so 0x10, 1_6 and 16 are equal. The first and
// last characters say what the literal is.
func goNumber(l literal) ([]piece, bool) {
	kind, number := token.INT, "integer"
	switch {
	case strings.HasPrefix(l.text, "'"):
		kind, number = token.CHAR, "character"
	case strings.HasSuffix(l.text, "i"):
		kind, number = token.IMAG, "imaginary"
	}
	v := constant.MakeFromLiteral(l.text, kind, 0)
	if v.Kind() == constant.Unknown && kind == token.INT && strings.ContainsAny(l.text, ".eEpP") {
		v, number = constant.MakeFromLiteral(l.text, token.FLOAT, 0), "real"
	}
	if kind == token.IMAG {
		v = constant.Imag(v)
	}
	if v.Kind() == constant.Unknown {
		return []piece{{}}, false
	}
	if f, _ := constant.Float64Val(v); v.Kind() == constant.Float && (math.IsInf(f, 0) || f == 0 && constant.Sign(v) != 0) {
		return []piece{{number: number}}, false // written out it would fill the memory
	}
	r, ok := new(big.Rat).SetString(v.ExactString())
	if !ok {
		return []piece{{number: number}}, false
	}
	digits, _ := r.FloatPrec() // a literal is always a decimal fraction
	return []piece{{text: r.FloatString(digits), number: number}}, true
}

// double writes the value that a program has for a number it holds as a double,
// without an exponent.
func double(text string) (string, bool) {
	f, err := strconv.ParseFloat(text, 64)
	if err != nil || math.IsInf(f, 0) {
		return "", false
	}
	return written(f), true
}

// written gives a whole number all its digits, and the shortest digits that
// mean f to any other.
func written(f float64) string {
	if f == math.Trunc(f) {
		return strconv.FormatFloat(f, 'f', 0, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}
