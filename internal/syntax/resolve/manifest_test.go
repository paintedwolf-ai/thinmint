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
