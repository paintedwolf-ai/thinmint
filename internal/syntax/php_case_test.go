package syntax

import (
	"fmt"
	"strings"
	"testing"
)

// drawn writes a draft without its places in the source.
func drawn(d *Draft) string {
	parts := map[Part][]string{}
	for name, children := range d.Parts {
		for _, c := range children {
			parts[name] = append(parts[name], drawn(c))
		}
	}
	return fmt.Sprint(d.Kind, d.Flags, d.Attrs, parts)
}

// TestWordsOfPHPInAnyCase writes the words of the language in other cases, which
// change nothing in PHP. A variable has its case, so that is another one.
func TestWordsOfPHPInAnyCase(t *testing.T) {
	t.Parallel()
	read := func(source string) string { return drawn(readWith(t, "php.yaml", leastWork, "<?php\n"+source)) }
	title := func(word string) string {
		start := len(word) - len(strings.TrimLeft(word, "_"))
		return word[:start] + strings.ToUpper(word[start:start+1]) + word[start+1:]
	}
	for _, source := range []string{
		"[isset]($x);", "[empty]($x);", "f([die]('a'));", "f([exit](1));", "[exit];", "[eval]('1;');", "[unset]($x);", "[print] 'a';",
		"[echo] 'a';", "[clone] $x;", "[require] 'a.php';", "[include_once] 'a.php';",
		"f(Cart::[class]);", "f([true], [false], [null]);", "f([__class__], [__dir__], [__file__], [__function__], [__line__], [__method__], [__namespace__], [__property__], [__trait__]);",
		"f(([int]) $x, ([string]) $x, ([bool]) $x, ([float]) $x, ([array]) $x, ([object]) $x, ([integer]) $x);",
		"function f([int] $a, [string] $b, [bool] $c, [float] $d, ?[array] $e, [object]|[null] $f, [callable] $g, [iterable] $h, [mixed] $i, [false]|[int] $j): [void] {}",
		"function f(): [never] {}", "function f(): [static] {}",
		"[final] [class] A [extends] B [implements] C { [public] [static] [function] a() { [return] [self]::b([parent]::c(), [static]::D); } [private] [const] D = 1; }",
		"class A { public $a { [get] => 1; [set] => 2; } }",
		"f($a [and] $b, $a [or] $b, $a [xor] $b, $a [instanceof] B);",
		"[if] ($x) {} [elseif] ($y) {} [else] {} [while] ($x) { [break]; } [foreach] ($x [as] $y) { [continue]; }",
		"[try] { [throw] [new] A; } [catch] (B $e) {} [finally] {}", "f([fn] () => 1, [function] () [use] ($x) {}, [match] ($x) { [default] => 1 });",
	} {
		as := func(change func(string) string) string {
			out, rest, found := "", source, true
			for {
				var before, word string
				if before, rest, found = strings.Cut(rest, "["); !found {
					return out + before
				}
				word, rest, _ = strings.Cut(rest, "]")
				out += before + change(word)
			}
		}
		plain := func(s string) string { return s }
		if strings.Contains(source, "[__class__]") {
			plain = strings.ToUpper // as they are written
		}
		want := read(as(plain))
		for _, change := range []func(string) string{strings.ToLower, strings.ToUpper, title} {
			if got := read(as(change)); got != want {
				t.Errorf("%s\ngot  %s\nwant %s", as(change), got, want)
			}
		}
	}
	for _, pair := range [][2]string{{"f($_GET);", "f($_get);"}, {"f($GLOBALS);", "f($globals);"}, {"f($this);", "f($This);"},
		{"isset($x);", "issetX($x);"}, {"isset($x);", "i\u017fset($x);"}, {"function f(int $x) {}", "function f(Integer $x) {}"}} {
		if read(pair[0]) == read(pair[1]) {
			t.Errorf("%s and %s are read as one", pair[0], pair[1])
		}
	}
}
