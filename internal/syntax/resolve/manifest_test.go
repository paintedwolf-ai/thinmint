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
		if name, pkg := crateName([]byte(c.data)); name != c.name || pkg.library != c.file {
			t.Errorf("%q: got (%q,%q), want (%q,%q)", c.data, name, pkg.library, c.name, c.file)
		}
	}
	full := pkg + "#" + strings.Repeat("x", cargoBytes-len(pkg)-1)
	for _, data := range []string{full, full + "x"} {
		if _, pkg := crateName([]byte(data)); (pkg.library != "") != (len(data) <= cargoBytes) {
			t.Errorf("size %d: file=%q", len(data), pkg.library)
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
		"quoted single segment project recognized": {
			toml: "[\"project\"]\nname = \"shop\"\n",
			want: true,
		},
		"individually quoted tool.poetry recognized": {
			toml: "[\"tool\".'poetry']\nname = \"shop\"\n",
			want: true,
		},
		"quoted literal dotted tool.poetry stays distinct": {
			toml: "[\"tool.poetry\"]\nname = \"shop\"\n",
			want: false,
		},
		"unclosed basic scalar after project fails closed": {
			toml: "[project]\nname = \"shop\"\nversion = \"1.0\n",
			want: false,
		},
		"unclosed literal scalar after project fails closed": {
			toml: "[project]\nname = \"shop\"\nversion = '1.0\n",
			want: false,
		},
		"nested multiline in inline table does not fabricate project": {
			toml: "metadata = { note = \"\"\"\n[project]\n[tool.pytest.ini_options]\nasyncio_mode = \"auto\"\n# \"\"\" }\n",
			want: false,
		},
		"valid project before multiline inline table fails closed": {
			toml: "[project]\nname = \"shop\"\nmetadata = { note = \"\"\"\n# \"\"\" }\n",
			want: false,
		},
		"closed inline table with brace and comment preserves project": {
			toml: "metadata = { note = \"a } # b\", nested = { x = 1 } } # comment\n[project]\nname = \"shop\"\n",
			want: true,
		},
		"array-of-tables project stays excluded": {
			toml: "[[project]]\nname = \"shop\"\n",
			want: false,
		},
		"ancestor array-of-tables tool excludes tool.poetry": {
			toml: "[[tool]]\n[tool.poetry]\nname = \"shop\"\n",
			want: false,
		},
		"quoted single segment array tool excludes tool.poetry": {
			toml: "[[\"tool\"]]\n[tool.poetry]\nname = \"shop\"\n",
			want: false,
		},
		"quoted literal dotted array tool.poetry does not exclude tool.poetry": {
			toml: "[[\"tool.poetry\"]]\n[tool.poetry]\nname = \"shop\"\n",
			want: true,
		},
		"unrelated array-of-tables does not exclude tool.poetry": {
			toml: "[[other]]\n[tool.poetry]\nname = \"shop\"\n",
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

func TestCargoCallerScope(t *testing.T) {
	const pkg = "[package]\nname='shop'\nversion='0.1.0'\n"
	const modern = "edition='2021'\n"
	const manual = "[[test]]\nname='client'\npath='tests/price.rs'\n"
	const alias = "extern crate shop as store;"
	const local = "mod store {pub fn total(x:i32)->i32{x+1}}"
	const test = "tests/price.rs"
	for _, c := range []struct {
		name, settings, root string
		want                 Outcome
	}{
		{"modern external", modern, local, External},
		{"older root", "", local, Unknown},
		{"inherited edition", "edition.workspace=true", local, Unknown},
		{"shared library", modern + "[lib]\npath='tests/price.rs'\nedition='2015'", local, Unknown},
		{"shared binary", modern + "[[bin]]\nname='client'\npath='tests/price.rs'\nedition='2015'", local, Unknown},
		{"ordinary binary", modern + "[[bin]]\nname='client'\npath='src/main.rs'", local, External},
		{"test override", modern + manual + "edition='2015'", local, Unknown},
		{"manual inherited", "edition.workspace=true\n" + manual, local, Unknown},
		{"root alias", modern, alias, Unknown},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := project(t, nil, map[string]string{
				"Cargo.toml": pkg + c.settings,
				"src/lib.rs": "pub fn total(x:i32)->i32{x*2}",
				test:         c.root + "\nmod nested {use store::total;\n#[test] fn price(){assert_eq!(total(2),4);} // call\n}",
			})
			id := p.Identity(at(t, p, test, "// call", "total"))
			if id.Outcome != c.want {
				t.Errorf("nested call resolved as %+v, want %v", id, c.want)
			}
		})
	}
}
