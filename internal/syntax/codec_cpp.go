package syntax

import (
	"go/constant"
	"go/token"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

var (
	cppNames = namesIn("cpp")

	cppConversion, cppIdentifier, cppEllipsis  = cppNames.kind("operator_cast"), cppNames.kind("identifier"), cppNames.kind("'...'")
	cppCompound, cppExpression, cppDeclaration = cppNames.kind("compound_statement"), cppNames.kind("expression_statement"), cppNames.kind("declaration")
	cppCall, cppArgumentList, cppLambda        = cppNames.kind("call_expression"), cppNames.kind("argument_list"), cppNames.kind("lambda_expression")
	cppAlias, cppFunction                      = cppNames.kind("alias_declaration"), cppNames.kind("function_declarator")
	cppDefinition, cppFunctionDefinition       = cppNames.kind("preproc_def"), cppNames.kind("preproc_function_def")
	cppStatement                               = cppNames.group("statement")

	cppArgumentsField, cppParameters, cppDeclarator = cppNames.field("arguments"), cppNames.field("parameters"), cppNames.field("declarator")
	cppNameField, cppTypeField, cppValueField       = cppNames.field("name"), cppNames.field("type"), cppNames.field("value")
)

// cppString reads a string or raw string with any prefix.
func cppString(l literal) ([]piece, bool) {
	i, j := strings.IndexByte(l.text, '"'), strings.LastIndexByte(l.text, '"')
	if i < 0 || i == j {
		return nil, false
	}
	body := l.text[i+1 : j]
	if strings.HasSuffix(l.text[:i], "R") {
		k := strings.IndexByte(body, '(')
		if k < 0 || len(body) < 2*k+2 {
			return nil, false
		}
		return []piece{{text: body[k+1 : len(body)-k-1]}}, true
	}
	text, ok := cppEscapes(body, l.text[:i])
	return []piece{{text: text}}, ok
}

// cppChar gives the code of the character. The value of several characters in
// one literal is up to the compiler.
func cppChar(l literal) ([]piece, bool) {
	i, j := strings.IndexByte(l.text, '\''), strings.LastIndexByte(l.text, '\'')
	if i < 0 || i == j {
		return []piece{{number: "character"}}, false
	}
	text, ok := cppEscapes(l.text[i+1:j], l.text[:i])
	if !ok || text == "" {
		return []piece{{number: "character"}}, false
	}
	r, size := utf8.DecodeRuneInString(text)
	if r == utf8.RuneError && size == 1 {
		r = rune(text[0])
	}
	return []piece{{text: strconv.Itoa(int(r)), number: "character"}}, size == len(text)
}

// cppEscapes reads what stands between the quotes. With L, u or U before them a
// numeric escape is a character, and otherwise it is a byte.
func cppEscapes(s, prefix string) (string, bool) {
	const simple, means = `nrtabfv\'"?`, "\n\r\t\a\b\f\v\\'\"?"
	digits := map[byte]struct {
		most, base int
	}{'x': {len(s), 16}, 'u': {4, 16}, 'U': {8, 16}}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '\\' {
			b.WriteByte(s[i])
			continue
		}
		if i++; i == len(s) {
			return "", false
		}
		if k := strings.IndexByte(simple, s[i]); k >= 0 {
			b.WriteByte(means[k])
			continue
		}
		if s[i] == '\n' {
			continue // a line continued
		}
		d, known := digits[s[i]]
		start := i + 1
		if !known {
			d.most, d.base, start = 3, 8, i
		}
		end := start
		for end < len(s) && end < start+d.most && strings.Contains("0123456789abcdef"[:d.base], strings.ToLower(s[end:end+1])) {
			end++
		}
		v, err := strconv.ParseUint(s[start:end], d.base, 32)
		switch {
		case err != nil:
			return "", false
		case s[i] == 'u' || s[i] == 'U' || prefix != "" && prefix != "u8":
			b.WriteRune(rune(v))
		case v < 256:
			b.WriteByte(byte(v))
		default:
			return "", false
		}
		i = end - 1
	}
	return b.String(), true
}

// cppNumber states a type only where the suffix leaves no choice. The other
// integer suffixes give the first type of a list that is large enough, and the
// size of long is up to the platform. The grammar takes a sign into the number.
func cppNumber(l literal) ([]piece, bool) {
	t := strings.ToLower(strings.ReplaceAll(l.text, "'", ""))
	unsigned, minus := strings.CutPrefix(t, "-")
	p, ok := cppUnsigned(strings.TrimPrefix(unsigned, "+"))
	if minus && p.text != "" && (p.number == "real" || p.text != "0") {
		p.text = "-" + p.text
		if p.number == "integer" && strings.Contains(t, "u") {
			return []piece{p}, false // it wraps around at the size of its type
		}
	}
	return []piece{p}, ok
}

func cppUnsigned(t string) (piece, bool) {
	hex := strings.HasPrefix(t, "0x")
	if hex && !strings.Contains(t, "p") || !hex && !strings.ContainsAny(t, ".e") {
		digits := strings.TrimRight(t, "ulz")
		p := piece{number: "integer"}
		switch t[len(digits):] {
		case "ll":
			p.typ = "long long int"
		case "ull", "llu":
			p.typ = "unsigned long long int"
		case "uz", "zu":
			p.typ = "::std::size_t"
		}
		v, ok := integer(digits, true)
		p.text = v
		if n, err := strconv.ParseUint(v, 10, 64); p.typ == "long long int" && (err != nil || n > math.MaxInt64) {
			p.typ = "" // one that is written in another base can be unsigned
		}
		return p, ok
	}
	p, size := piece{number: "real"}, 64
	digits := strings.TrimRight(t, "fl")
	switch t[len(digits):] {
	case "f":
		p.typ, size = "float", 32
	case "l":
		p.typ = "long double"
	}
	f, err := strconv.ParseFloat(digits, size) // no f16 or bf16
	if err != nil {
		return p, false
	}
	p.text = written(f)
	if p.typ != "long double" {
		return p, true
	}
	// Its precision is up to the platform, so only a value that every one has counts.
	exact := constant.MakeFromLiteral(digits, token.FLOAT, 0)
	return p, constant.Compare(exact, token.EQL, constant.MakeFloat64(f))
}

// cppName writes the name of an operator in one way. The declarator of a
// conversion operator has its parameters too.
func cppName(l literal) ([]piece, bool) {
	rest, ok := strings.CutPrefix(l.text, "operator")
	if !ok || rest == "" || cppLetter(rest[0]) {
		return []piece{{text: strings.Join(strings.Fields(l.text), "")}}, true
	}
	if l.node.is(cppConversion) {
		rest = rest[:max(strings.LastIndexByte(rest, '('), 0)]
	}
	words := strings.Fields(rest)
	if len(words) > 0 && cppLetter(words[0][0]) {
		return []piece{{text: "operator " + strings.Join(words, " ")}}, true
	}
	return []piece{{text: "operator" + strings.Join(words, "")}}, true
}

// cppSuffix names the operator that a literal with this suffix calls.
func cppSuffix(l literal) ([]piece, bool) { return []piece{{text: `operator""` + l.text}}, true }

// cppType gives a built-in type with several words the name that the standard
// uses, so long unsigned and unsigned long int are one type.
func cppType(l literal) ([]piece, bool) {
	n := map[string]int{}
	for _, w := range strings.Fields(l.text) {
		n[w]++
	}
	name := "int"
	for _, w := range []string{"char", "double"} {
		if n[w] > 0 {
			name = w
		}
	}
	switch {
	case n["short"] > 0:
		name = "short int"
	case n["long"] > 0:
		name = strings.Repeat("long ", n["long"]) + name
	}
	if n["unsigned"] > 0 {
		name = "unsigned " + name
	} else if n["signed"] > 0 && name == "char" {
		name = "signed char"
	}
	for w := range n {
		if !slices.Contains([]string{"char", "double", "int", "short", "long", "unsigned", "signed", "const", "volatile"}, w) {
			return nil, false
		}
	}
	return []piece{{text: name}}, true
}

// cppPath reads the header in #include <a.h>.
func cppPath(l literal) ([]piece, bool) { return []piece{{text: strings.Trim(l.text, "<>")}}, true }
