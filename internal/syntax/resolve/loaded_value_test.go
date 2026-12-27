package resolve

import "testing"

func TestLoadedValueAgreement(t *testing.T) {
	t.Parallel()
	namespace := Identity{Outcome: External, Module: "mod"}
	value := namespace
	value.flags |= flagLoaded
	for _, pair := range [][]Identity{{namespace, value}, {value, namespace}} {
		if got := agree(pair, "different sources"); got.Outcome != Unknown {
			t.Errorf("mixed namespace and loaded value agree as %v", got)
		}
	}
	if !agree([]Identity{value, value}, "different sources").LoadedValue() {
		t.Error("lost the common loaded identity")
	}
	if got := agree([]Identity{namespace.member("property"), value.member("property")}, "different sources"); got.Outcome != External || got.LoadedValue() {
		t.Errorf("explicit member lost its identity: %v", got)
	}
}
