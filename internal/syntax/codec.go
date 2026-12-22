package syntax

import (
	"go/constant"
	"go/token"
	"strconv"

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
}

// codec reads the literals of one form. It is false for text it cannot read.
type codec struct {
	form string
	read func(literal) ([]piece, bool)
}

var codecs = map[string]codec{
	"go_string":      {"text", goText},
	"go_raw":         {"text", goText},
	"go_rune":        {"number", goNumber},
	"go_number":      {"number", goNumber},
	"python_string":  {"text", pythonString},
	"python_number":  {"number", pythonNumber},
	"python_spec":    {"text", pythonSpec},
	"ruby_string":    {"text", rubyString},
	"ruby_symbol":    {"symbol", rubyString},
	"ruby_regex":     {"pattern", rubyRegex},
	"ruby_heredoc":   {"text", rubyHeredoc},
	"ruby_character": {"text", rubyCharacter},
	"ruby_number":    {"number", rubyNumber},
	"php_string":     {"text", phpString},
	"php_heredoc":    {"text", phpHeredoc},
	"php_number":     {"number", phpNumber},
	"rust_char":      {"text", rustChar},
	"rust_name":      {"text", rustName},
	"rust_number":    {"number", rustNumber},
	"rust_text":      {"text", rustText},
	"java_number":    {"number", javaNumber},
	"java_text":      {"text", javaText},
	"kotlin_text":    {"text", kotlinText},
	"kotlin_part":    {"text", kotlinPart},
	"kotlin_name":    {"text", kotlinName},
	"kotlin_label":   {"text", kotlinLabel},
	"decimal_number": {"number", decimalNumber},
	"swift_text":     {"text", swiftText},
	"swift_part":     {"text", swiftPart},
	"csharp_text":    {"text", csharpText},
	"csharp_part":    {"text", csharpPart},
	"csharp_name":    {"text", csharpName},
	"csharp_format":  {"text", csharpFormat},
	"js_string":      {"text", jsString},
	"js_template":    {"text", jsString},
	"js_text":        {"text", jsText},
	"js_name":        {"text", jsName},
	"js_number":      {"number", jsNumber},
	"js_regex":       {"pattern", jsRegex},
	"jsx_text":       {"text", jsxText},
	"jsx_string":     {"text", jsxString},
	"jsx_character":  {"text", jsxCharacter},
}

// IsCodec reports whether a table can name a codec to read a format text.
func IsCodec(name string) bool { return codecs[name].form == "text" }

func goText(l literal) ([]piece, bool) {
	s, err := strconv.Unquote(l.text)
	return []piece{{text: s}}, err == nil
}

// goNumber gives the exact value, so 0x10, 1_6 and 16 are equal. A rune is a
// number, and an imaginary one ends in j.
func goNumber(l literal) ([]piece, bool) {
	for _, kind := range []token.Token{token.INT, token.FLOAT, token.CHAR, token.IMAG} {
		v := constant.MakeFromLiteral(l.text, kind, 0)
		if kind == token.IMAG && v.Kind() != constant.Unknown {
			return []piece{{text: constant.Imag(v).ExactString() + "j"}}, true
		}
		if v.Kind() != constant.Unknown {
			return []piece{{text: v.ExactString()}}, true
		}
	}
	return nil, false
}
