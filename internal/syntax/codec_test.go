package syntax

import "testing"

// A codec gives the value that the program has, or says that it cannot.
func TestCodecs(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		codec, source, want string
		ok                  bool
	}{
		{"js_string", `'a\'\x41\u{1F600}'`, "a'A\U0001F600", true},
		{"js_string", `"\uD83D\uDE00"`, "\U0001F600", true},
		{"js_string", `"\101"`, "A", true},
		{"js_string", `"\477"`, "'7", true}, // an octal escape ends before 256
		{"js_number", "9007199254740993", "9007199254740992", true},
		{"js_number", "9007199254740993n", "9007199254740993n", true},
		{"js_number", "0x10", "16", true},
		{"js_number", "1_000.5", "1000.5", true},
		{"js_name", `'a b'`, "a b", true},
		{"js_name", "a", "a", true},
		{"jsx_text", "\n  a &amp; b\n  c\n", "a & b c", true},
		{"jsx_string", `"a &lt; b"`, "a < b", true},
		{"java_text", `"a\tb\101\uD83D\uDE00"`, "a\tbA\U0001F600", true},
		{"java_text", "\"\"\"\n    a\n      b\n    \"\"\"", "a\n  b\n", true},
		{"java_number", "0x1F_FFL", "8191", true},
		{"java_number", "017", "15", true},
		{"decimal_number", "017", "17", true},
		{"kotlin_name", "`a b`", "a b", true},
		{"swift_text", `#"a\n\#n"#`, "a\\n\n", true},
		{"csharp_text", `@"a\""b"`, `a\"b`, true},
		{"csharp_text", `"a\x41"`, "aA", true},
		{"go_raw", "`\\n`", `\n`, true},
	} {
		pieces, ok := codecs[c.codec].read(literal{text: c.source})
		if ok != c.ok || len(pieces) != 1 || pieces[0].text != c.want {
			t.Errorf("%s of %s: got %+v, %v", c.codec, c.source, pieces, ok)
		}
	}
	for codec, source := range map[string]string{"js_string": `"\uD83D"`, "js_number": "1e999", "java_text": `"\uD83D00DE00"`} {
		if pieces, ok := codecs[codec].read(literal{text: source}); ok {
			t.Errorf("%s of %s: got %+v, and it has no exact value", codec, source, pieces)
		}
	}
}
