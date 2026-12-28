package resolve

import (
	"strings"
	"testing"
)

func TestCargoLibrary(t *testing.T) {
	const base = "[package]\nname='little-shop'\n"
	const pkg = base + "edition='2021'\n"
	const bin = "\n[[bin]]\nname='shop-cli'\npath='src/main.rs'"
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
		{base, "little_shop", "src/lib.rs"},
		{base + "edition='2015'" + bin, "little_shop", "src/lib.rs"},
		{base + "edition.workspace=true", "little_shop", "src/lib.rs"},
		{base + "edition.workspace=true" + bin, "little_shop", "src/lib.rs"},
		{base + "edition.workspace=true\nautolib=false", "little_shop", ""},
		{base + "edition.workspace=false", "little_shop", ""},
		{base + "edition=2015", "little_shop", ""},
		{base + "edition='invalid'", "little_shop", ""},
		{base + "autolib='true'", "little_shop", ""},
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

func TestManifestInstallerTOMLContinuations(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		toml string
		want bool
	}{
		"quoted bracket before project section": {
			toml: "[tool.pytest.ini_options]\nmarkers = [\"slow: [network\"]\n[project]\nname = \"shop\"\n",
			want: true,
		},
		"comment bracket before project section": {
			toml: "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\", # [todo\n]\n[project]\nname = \"shop\"\n",
			want: true,
		},
		"unclosed array before project section fails closed": {
			toml: "[tool.pytest.ini_options]\nmarkers = [\n  \"slow\"\n[project]\nname = \"shop\"\n",
			want: false,
		},
		"valid project before unclosed array fails closed": {
			toml: "[project]\nname = \"shop\"\n[tool.pytest.ini_options]\nmarkers = [\n  \"slow\"\n",
			want: false,
		},
		"valid project before closed array succeeds": {
			toml: "[project]\nname = \"shop\"\n[tool.pytest.ini_options]\nmarkers = [\n  \"slow\",\n]\n",
			want: true,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ps := paths{packaging: map[string]bool{}}
			ps.manifest("pyproject.toml", []byte(tc.toml))
			if got := ps.packaging["."]; got != tc.want {
				t.Errorf("packaging[\".\"] = %t, want %t", got, tc.want)
			}
		})
	}
}
