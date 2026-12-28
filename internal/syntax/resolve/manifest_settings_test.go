package resolve

import "testing"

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
