package graph

import (
	"maps"
	"slices"
	"strings"
	"testing"

	ts "github.com/tree-sitter/go-tree-sitter"
)

func TestRegisteredAdaptersValid(t *testing.T) {
	want := []string{"go", "py", "js", "ts", "tsx", "rs", "java", "kt", "cs", "rb", "php", "swift", "cpp"}
	surfaces := Surfaces()
	if len(surfaces) != len(want) {
		t.Fatalf("Surfaces() returned %d entries, want %d", len(surfaces), len(want))
	}
	for i, name := range want {
		info := surfaces[i]
		if info.Name != name {
			t.Errorf("Surfaces()[%d].Name = %q, want %q", i, info.Name, name)
		}
		a := adapterFor(name)
		if a == nil {
			t.Fatalf("adapterFor(%q) = nil", name)
		}
		if err := validateAdapter(a); err != nil {
			t.Errorf("validateAdapter(%q) failed: %v", name, err)
		}
		p := ts.NewParser()
		err := p.SetLanguage(ts.NewLanguage(a.grammar()))
		p.Close()
		if err != nil {
			t.Errorf("adapter %q grammar failed to load: %v", name, err)
		}
		for _, ext := range info.Extensions {
			if got := Language("dir/sample." + ext); got != name {
				t.Errorf("Language(%q) = %q, want %q", "dir/sample."+ext, got, name)
			}
		}
	}
}

func TestAdapterTestFileRules(t *testing.T) {
	cases := []struct {
		path string
		want bool
	}{
		{"pkg/foo_test.go", true},
		{"pkg/foo.go", false},
		{"tests/test_foo.py", true},
		{"pkg/foo_test.py", true},
		{"pkg/foo.py", false},
		{"src/foo.test.js", true},
		{"src/foo.spec.ts", true},
		{"src/__tests__/foo.tsx", true},
		{"src/foo.ts", false},
		{"src/lib.rs", true},
		{"src/test/java/com/example/Calc.java", true},
		{"src/androidTest/java/com/example/Calc.java", true},
		{"test/Calc.java", true},
		{"src/main/java/com/example/CalcTest.java", true},
		{"src/main/java/com/example/CalcTests.java", true},
		{"src/main/java/com/example/CalcIT.java", true},
		{"src/main/java/com/example/Calc.java", false},
		{"src/test/kotlin/com/example/Calc.kt", true},
		{"src/androidTest/kotlin/com/example/Calc.kt", true},
		{"test/Calc.kt", true},
		{"src/main/kotlin/com/example/CalcTest.kt", true},
		{"src/main/kotlin/com/example/CalcTests.kt", true},
		{"src/main/kotlin/com/example/CalcSpec.kt", true},
		{"src/main/kotlin/com/example/Calc.kt", false},
		{"test/MyApp.Tests/Calc.cs", true},
		{"test/MyApp.Test/Calc.cs", true},
		{"test/MyApp.Specs/Calc.cs", true},
		{"src/CalcTests.cs", true},
		{"src/CalcTest.cs", true},
		{"src/CalcSpecs.cs", true},
		{"src/Calc.cs", false},
		{"spec/calc_spec.rb", true},
		{"test/calc_test.rb", true},
		{"test/test_calc.rb", true},
		{"test/spec_calc.rb", true},
		{"spec/spec_helper.rb", false},
		{"test/test_helper.rb", false},
		{"lib/calc.rb", false},
		{"tests/Calc.php", true},
		{"src/CalcTest.php", true},
		{"src/Calc.php", false},
		{"Tests/MyPkgTests/Calc.swift", true},
		{"Sources/MyPkg/CalcTests.swift", true},
		{"Sources/MyPkg/Calc.swift", false},
		{"test/calc.cc", true},
		{"tests/calc.cpp", true},
		{"src/calc_test.cc", true},
		{"src/calc.test.cpp", true},
		{"src/test_calc.cxx", true},
		{"src/calc.cc", false},
		{"test/calc_test.h", false},
		{"tests/helper.hpp", false},
		{"src/test_calc.hxx", false},
		{"src/calc_test.hh", false},
	}
	for _, tc := range cases {
		if got := TestFile(tc.path); got != tc.want {
			t.Errorf("TestFile(%q) = %v, want %v", tc.path, got, tc.want)
		}
	}
}

func TestHalfRegisteredAdapterRejected(t *testing.T) {
	complete := func() *adapter {
		base := *adapterFor("go")
		base.name = "toy"
		base.displayName = "Toy"
		base.extensions = []string{"toy"}
		base.capabilities = maps.Clone(base.capabilities)
		return &base
	}

	if err := validateAdapter(complete()); err != nil {
		t.Fatalf("complete control adapter failed validation: %v", err)
	}

	cases := []struct {
		capability string
		breakIt    func(*adapter)
	}{
		{"displayName", func(a *adapter) { a.displayName = "" }},
		{"extensions", func(a *adapter) { a.extensions = nil }},
		{"extensions", func(a *adapter) { a.extensions = []string{".toy"} }},
		{"testFile", func(a *adapter) { a.testFile = nil }},
		{"grammar", func(a *adapter) { a.grammar = nil }},
		{"defaultFramework", func(a *adapter) { a.defaultFramework = "" }},
		{"params", func(a *adapter) { a.params = nil }},
		{"function", func(a *adapter) { a.function = nil }},
		{"imports", func(a *adapter) { a.imports = nil }},
		{"resolveDef", func(a *adapter) { a.resolveDef = nil }},
		{"sizeOf", func(a *adapter) { a.sizeOf = nil }},
		{"messageOf", func(a *adapter) { a.messageOf = nil }},
		{"capabilities", func(a *adapter) { a.capabilities = nil }},
		{"checks", func(a *adapter) { delete(a.capabilities, "checks") }},
		{"interactions", func(a *adapter) { a.capabilities["interactions"] = CapabilityStatus{Supported: false, Reason: "   "} }},
		{"checks", func(a *adapter) { a.capabilities["checks"] = CapabilityStatus{Supported: true, Reason: "unexpected"} }},
		{"bogus_cap", func(a *adapter) { a.capabilities["bogus_cap"] = supportedCapability() }},
	}

	for _, tc := range cases {
		a := complete()
		tc.breakIt(a)
		err := validateAdapter(a)
		if err == nil {
			t.Errorf("validateAdapter with missing %q succeeded, want error", tc.capability)
			continue
		}
		msg := err.Error()
		if !strings.Contains(msg, "toy") || !strings.Contains(msg, tc.capability) {
			t.Errorf("validateAdapter error %q must name surface %q and capability %q", msg, "toy", tc.capability)
		}
	}

	unnamed := complete()
	unnamed.name = ""
	if err := validateAdapter(unnamed); err == nil || !strings.Contains(err.Error(), "name") {
		t.Errorf("validateAdapter with empty name = %v, want error naming \"name\"", err)
	}

	if err := validateAdapter(nil); err == nil {
		t.Errorf("validateAdapter(nil) = nil, want error")
	}
}

func TestRegisterAdapterPanicsOnInvalidOrDuplicate(t *testing.T) {
	mustPanic := func(label string, fn func(), wantSubstrs ...string) {
		t.Helper()
		defer func() {
			r := recover()
			if r == nil {
				t.Errorf("%s: expected panic, got none", label)
				return
			}
			msg, _ := r.(string)
			for _, sub := range wantSubstrs {
				if !strings.Contains(msg, sub) {
					t.Errorf("%s: panic %q missing %q", label, msg, sub)
				}
			}
		}()
		fn()
	}

	half := *adapterFor("go")
	half.name = "broken"
	half.extensions = []string{"brk"}
	half.grammar = nil
	mustPanic("half-registered", func() { registerAdapter(&half) }, "broken", "grammar")

	dupSurface := *adapterFor("go")
	dupSurface.extensions = []string{"go2"}
	mustPanic("duplicate surface", func() { registerAdapter(&dupSurface) }, "go", "duplicate")

	dupExt := *adapterFor("go")
	dupExt.name = "go-clone"
	dupExt.extensions = slices.Clone(adapterFor("go").extensions)
	mustPanic("duplicate extension", func() { registerAdapter(&dupExt) }, "go-clone", "go")
}
