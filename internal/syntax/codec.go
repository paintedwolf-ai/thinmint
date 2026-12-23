package syntax

import (
	"go/constant"
	"go/token"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// literal is what a codec reads. Most need only the text.
type literal struct {
	text   string
	node   *node
	source []byte
}

// piece is decoded text, the name in a hole that the grammar left inside plain
// text, or a hole that it parsed.
type piece struct {
	text string
	hole bool
	node *node  // or a node inside the literal, which is converted
	form string // instead of the codec's, when the literal's prefix decides it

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
	form  string
	read  func(literal) ([]piece, bool)
	knows string // the kinds of the children that it reads, or holes for any
}

// holes stands for every named child, of which the codec converts what it does not read.
const holes = "*"

// knowsAll reports whether the codec knows what each child is.
func (c codec) knowsAll(kids []kid) bool {
	return c.knows == holes || !slices.ContainsFunc(kids, func(k kid) bool {
		return k.node.IsNamed() && !k.node.IsExtra() && !slices.Contains(strings.Fields(c.knows), kindName(k.node))
	})
}

// longestNumber limits the length of a number that is read. The time to read
// one grows faster than its length.
const longestNumber = 10000

// decode is false for text that a codec did not expect. The source is not
// trusted, so what goes wrong in a codec costs only the literal.
func (c codec) decode(l literal) (out []piece, ok bool) {
	defer func() {
		if recover() != nil {
			out, ok = []piece{{}}, false
		}
	}()
	if c.form == "number" && len(l.text) > longestNumber {
		return []piece{{}}, false
	}
	return c.read(l)
}

var codecs = map[string]codec{
	"cpp_char":         {form: "number", read: cppChar, knows: "character escape_sequence"},
	"cpp_name":         {form: "text", read: cppName},
	"cpp_number":       {form: "number", read: cppNumber},
	"cpp_path":         {form: "symbol", read: cppPath},
	"cpp_string":       {form: "text", read: cppString, knows: "escape_sequence string_content raw_string_content raw_string_delimiter"},
	"cpp_suffix":       {form: "text", read: cppSuffix},
	"cpp_type":         {form: "text", read: cppType},
	"csharp_number":    {form: "number", read: csharpNumber},
	"csharp_character": {form: "number", read: csharpCharacter, knows: "character_literal_content escape_sequence"},
	"swift_number":     {form: "number", read: swiftNumber},
	"swift_name":       {form: "text", read: swiftName},
	"swift_label":      {form: "text", read: swiftLabel},
	"swift_raw_part":   {form: "text", read: swiftRawPart},
	"swift_regex":      {form: "pattern", read: swiftRegex},
	"go_string":        {form: "text", read: goText, knows: "escape_sequence interpreted_string_literal_content"},
	"go_raw":           {form: "text", read: goText, knows: "raw_string_literal_content"},
	"go_rune":          {form: "number", read: goNumber},
	"go_number":        {form: "number", read: goNumber},
	"python_string":    {form: "text", read: pythonString, knows: "string_start string_content string_end interpolation"},
	"python_number":    {form: "number", read: pythonNumber},
	"python_spec":      {form: "text", read: pythonSpec, knows: holes},
	"ruby_string":      {form: "text", read: rubyString, knows: "string_content escape_sequence interpolation"},
	"ruby_symbol":      {form: "symbol", read: rubyString, knows: "string_content escape_sequence interpolation"},
	"ruby_regex":       {form: "pattern", read: rubyRegex, knows: "string_content escape_sequence interpolation"},
	"ruby_heredoc":     {form: "text", read: rubyHeredoc},
	"ruby_character":   {form: "text", read: rubyCharacter},
	"ruby_number":      {form: "number", read: rubyNumber, knows: "float integer rational"},
	"php_string":       {form: "text", read: phpString, knows: holes},
	"php_heredoc":      {form: "text", read: phpHeredoc, knows: "heredoc_start heredoc_body heredoc_end nowdoc_body"},
	"php_number":       {form: "number", read: phpNumber},
	"rust_char":        {form: "number", read: rustChar},
	"rust_name":        {form: "text", read: rustName},
	"rust_number":      {form: "number", read: rustNumber},
	"rust_text":        {form: "text", read: rustText, knows: "escape_sequence string_content"},
	"java_number":      {form: "number", read: javaNumber},
	"java_text":        {form: "text", read: javaText, knows: "escape_sequence multiline_string_fragment string_fragment"},
	"java_character":   {form: "number", read: javaCharacter},
	"kotlin_text":      {form: "text", read: kotlinText, knows: "escape_sequence string_content"},
	"kotlin_part":      {form: "text", read: kotlinPart},
	"kotlin_name":      {form: "text", read: kotlinName},
	"kotlin_label":     {form: "text", read: kotlinLabel},
	"kotlin_number":    {form: "number", read: kotlinNumber},
	"kotlin_character": {form: "number", read: kotlinCharacter, knows: "escape_sequence"},
	"swift_text":       {form: "text", read: swiftText, knows: "line_str_text multi_line_str_text raw_str_continuing_indicator raw_str_end_part raw_str_part str_escaped_char"},
	"swift_part":       {form: "text", read: swiftPart},
	"csharp_text":      {form: "text", read: csharpText, knows: "escape_sequence string_literal_content string_literal_encoding raw_string_content raw_string_end raw_string_start"},
	"csharp_part":      {form: "text", read: csharpPart},
	"csharp_name":      {form: "text", read: csharpName},
	"csharp_format":    {form: "text", read: csharpFormat},
	"js_string":        {form: "text", read: jsString, knows: "escape_sequence string_fragment"},
	"js_template":      {form: "text", read: jsString, knows: "escape_sequence string_fragment"},
	"js_text":          {form: "text", read: jsText},
	"js_name":          {form: "text", read: jsName},
	"js_number":        {form: "number", read: jsNumber},
	"js_regex":         {form: "pattern", read: jsRegex, knows: "regex_flags regex_pattern"},
	"jsx_text":         {form: "text", read: jsxText},
	"jsx_string":       {form: "text", read: jsxString, knows: "escape_sequence string_fragment html_character_reference"},
	"jsx_character":    {form: "text", read: jsxCharacter},
}

// IsCodec reports whether a table can name a codec to read a format text.
func IsCodec(name string) bool { return codecs[name].read != nil }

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
