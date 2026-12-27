package resolve

import (
	"strings"
	"testing"
)

func TestCargoLibrary(t *testing.T) {
	const pkg = "[package]\nname='little-shop'\nedition='2021'\n"
	for _, c := range []struct{ data, name, file string }{
		{pkg, "little_shop", "src/lib.rs"},
		{pkg + "autolib=false", "little_shop", ""},
		{pkg + "autolib=false\n[lib] # local\nname='cart'\npath='src/a#b.rs'", "cart", "src/a#b.rs"},
		{"lib.path=\"s\\u0072c/shop.rs\"\n" + pkg, "little_shop", "src/shop.rs"},
		{pkg + "description=\"\"\"\n[lib]\npath='other.rs'\n\"\"\"", "little_shop", "src/lib.rs"},
		{pkg + "[lib]\nPath='other.rs'", "little_shop", "src/lib.rs"},
		{pkg + "[lib]\npath='../other.rs'", "little_shop", ""},
		{pkg + "[lib]\npath=42", "little_shop", ""},
		{pkg + "[lib]\npath='unfinished", "", ""},
		{"[workspace]\n[lib]\nname='cart'", "", ""},
		{"[package]\nname='cart'\nedition.workspace=true", "cart", ""},
	} {
		if name, file := crateName([]byte(c.data)); name != c.name || file != c.file {
			t.Errorf("%q: got (%q,%q), want (%q,%q)", c.data, name, file, c.name, c.file)
		}
	}
	full := pkg + "#" + strings.Repeat("x", cargoBytes-len(pkg)-1)
	for _, data := range []string{full, full + "x"} {
		if _, file := crateName([]byte(data)); (file != "") != (len(data) <= cargoBytes) {
			t.Errorf("size %d: file=%q", len(data), file)
		}
	}
}
