package graph

import (
	"slices"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func rubyHasUnknown(t *Test, reason string) bool {
	return slices.ContainsFunc(t.Unknowns, func(u *Unknown) bool { return u.Reason == reason })
}

func TestRubyRSpecMatchersAndNegation(t *testing.T) {
	src := `require 'rspec'
RSpec.describe 'matchers' do
  it 'covers core matchers' do
    expect(a(1)).to eq(3)
    expect(b(1)).not_to eql(4)
    expect(c(1)).to be(target)
    expect(d(1)).to include(2)
    expect(e(1)).not_to include(9)
    expect(g(1)).to match(/ok/)
    expect(h(1)).to be_empty
    expect(k(1)).not_to be_empty
    expect { risky() }.to raise_error(ArgumentError)
  end
end
`
	tests := withTables(t, fw.Builtin(), map[string]string{"matchers_spec.rb": src})
	if len(tests) != 1 {
		t.Fatalf("got %d tests, want 1", len(tests))
	}
	x := tests[0]
	if x.Framework != "rspec" {
		t.Errorf("framework = %q, want rspec", x.Framework)
	}
	wantKinds := []string{"equal", "not_equal", "identity", "contains", "excludes", "pattern", "length", "not_length", "throws"}
	if len(x.Checks) != len(wantKinds) {
		t.Fatalf("got %d checks (%+v), want %d", len(x.Checks), x.Checks, len(wantKinds))
	}
	for i, want := range wantKinds {
		if x.Checks[i].Kind != want {
			t.Errorf("check[%d].Kind = %q, want %q", i, x.Checks[i].Kind, want)
		}
	}
	if x.Checks[0].Operands[0].Name != "a" || x.Checks[0].Operands[1].Raw != "3" {
		t.Errorf("eq operands = (%s, %s), want (a, 3)", x.Checks[0].Operands[0].Name, x.Checks[0].Operands[1].Raw)
	}
	if x.Checks[6].Operands[1].Raw != "0" || x.Checks[7].Operands[1].Raw != "0" {
		t.Errorf("be_empty length operands = (%s, %s), want (0, 0)", x.Checks[6].Operands[1].Raw, x.Checks[7].Operands[1].Raw)
	}
}

func TestRubyRSpecLetLazyAndBeforeHooks(t *testing.T) {
	t.Run("lazy let and nested override", func(t *testing.T) {
		src := `RSpec.describe 'calc' do
  let(:base) { f(1) }
  let(:unused) { opaque_call() }

  context 'outer' do
    it 'uses outer let' do
      expect(base).to eq(3)
    end
  end

  context 'inner override' do
    let(:base) { g(2) }
    it 'uses overridden let' do
      expect(base).to eq(4)
    end
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"let_spec.rb": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if tests[0].Checks[0].Operands[0].Name != "f" {
			t.Errorf("outer check operand = %q, want f", tests[0].Checks[0].Operands[0].Name)
		}
		if tests[1].Checks[0].Operands[0].Name != "g" {
			t.Errorf("inner check operand = %q, want g", tests[1].Checks[0].Operands[0].Name)
		}
		// Lazy let(:unused) must not be evaluated in either test.
		for _, tc := range tests {
			for _, op := range tc.Operations {
				if op.Name == "opaque_call" {
					t.Errorf("unused lazy let was evaluated in %q", tc.Name)
				}
			}
		}
	})

	t.Run("before hook ivar flow", func(t *testing.T) {
		src := `RSpec.describe 'hooks' do
  before(:each) do
    @val = f(1)
  end

  it 'reads ivar from before' do
    expect(@val).to eq(3)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"before_spec.rb": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got tests=%d checks=%+v", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" {
			t.Errorf("before ivar flow lost: got %q, want f", tests[0].Checks[0].Operands[0].Name)
		}
	})

	t.Run("multi-statement let with local assignment", func(t *testing.T) {
		src := `RSpec.describe 'multi' do
  let(:val) do
    tmp = f(1)
    tmp
  end

  it 'reads multi-statement let' do
    expect(val).to eq(3)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"multi_let_spec.rb": src})
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("got tests=%d checks=%+v", len(tests), tests[0].Checks)
		}
		if tests[0].Checks[0].Operands[0].Name != "f" {
			t.Errorf("multi-statement let flow lost: got %q, want f", tests[0].Checks[0].Operands[0].Name)
		}
	})
}

func TestRubyMinitestAndMinitestSpec(t *testing.T) {
	t.Run("minitest expected first and trailing message", func(t *testing.T) {
		src := `require 'minitest/autorun'
class CalcTest < Minitest::Test
  def setup
    @val = f(1)
  end

  def test_adds
    assert_equal 3, @val, "should equal 3"
    refute_nil g(2)
    assert_raises(ArgumentError) { risky() }
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"calc_test.rb": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		x := tests[0]
		if x.Framework != "minitest" {
			t.Errorf("framework = %q, want minitest", x.Framework)
		}
		if len(x.Checks) != 3 {
			t.Fatalf("got %d checks, want 3", len(x.Checks))
		}
		if x.Checks[0].Kind != "equal" || x.Checks[0].Operands[0].Name != "f" || x.Checks[0].Operands[1].Raw != "3" {
			t.Errorf("assert_equal check = %+v, want equal(actual=f, expected=3)", x.Checks[0])
		}
		if x.Checks[1].Kind != "present" || x.Checks[2].Kind != "throws" {
			t.Errorf("other checks = (%s, %s), want (present, throws)", x.Checks[1].Kind, x.Checks[2].Kind)
		}
	})

	t.Run("minitest spec underscore and direct forms", func(t *testing.T) {
		src := `require 'minitest/spec'
describe 'calc' do
  it 'checks both forms' do
    _(f(1)).must_equal 3
    _(g(1)).wont_be_nil
    h(1).must_match(/ok/)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"calc_spec.rb": src})
		if len(tests) != 1 || len(tests[0].Checks) != 3 {
			t.Fatalf("got tests=%d checks=%+v", len(tests), tests[0].Checks)
		}
		c0 := tests[0].Checks[0]
		if c0.Kind != "equal" || c0.Operands[0].Name != "f" || c0.Operands[1].Raw != "3" {
			t.Errorf("must_equal = %+v, want equal(f, 3)", c0)
		}
		if tests[0].Checks[1].Kind != "present" || tests[0].Checks[2].Kind != "pattern" {
			t.Errorf("other checks = (%s, %s), want (present, pattern)", tests[0].Checks[1].Kind, tests[0].Checks[2].Kind)
		}
	})
}

func TestRubyStopBoundaries(t *testing.T) {
	t.Run("shared example group", func(t *testing.T) {
		pos := `RSpec.shared_examples 'reusable' do
  it 'checks' do
    expect(f(1)).to eq(3)
  end
end
`
		ctrl := `RSpec.describe 'plain' do
  it 'checks' do
    expect(f(1)).to eq(3)
  end
end
`
		posTests := withTables(t, fw.Builtin(), map[string]string{"shared_spec.rb": pos})
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"shared_spec.rb": ctrl})
		if len(posTests) != 1 || !rubyHasUnknown(posTests[0], "shared example group") {
			t.Errorf("shared_examples must emit unknown 'shared example group', got %+v", posTests[0].Unknowns)
		}
		if len(ctrlTests) != 1 || rubyHasUnknown(ctrlTests[0], "shared example group") {
			t.Errorf("plain describe must not emit 'shared example group', got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("include_context and cross-file subject override", func(t *testing.T) {
		pos := `RSpec.describe 'outer' do
  subject { f(1) }
  context 'nested' do
    include_context 'other_file_subject'
    it 'uses subject' do
      expect(subject).to eq(3)
    end
  end
end
`
		ctrl := `RSpec.describe 'outer' do
  subject { f(1) }
  context 'nested' do
    it 'uses subject' do
      expect(subject).to eq(3)
    end
  end
end
`
		posTests := withTables(t, fw.Builtin(), map[string]string{"subj_spec.rb": pos})
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"subj_spec.rb": ctrl})
		if len(posTests) != 1 || !rubyHasUnknown(posTests[0], "shared example group") {
			t.Errorf("include_context subject override must stay unresolved, got %+v", posTests[0].Unknowns)
		}
		if len(ctrlTests) != 1 || len(ctrlTests[0].Unknowns) != 0 || ctrlTests[0].Checks[0].Operands[0].Name != "f" {
			t.Errorf("local subject control should resolve to f without unknowns, got unknowns=%+v checks=%+v", ctrlTests[0].Unknowns, ctrlTests[0].Checks)
		}
	})

	t.Run("custom matcher stays unresolved", func(t *testing.T) {
		pos := `RSpec.describe 'custom' do
  it 'uses custom matcher' do
    expect(f(1)).to be_a_valid_widget(3)
  end
end
`
		ctrl := `RSpec.describe 'core' do
  it 'uses core matcher' do
    expect(f(1)).to eq(3)
  end
end
`
		posTests := withTables(t, fw.Builtin(), map[string]string{"custom_spec.rb": pos})
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"custom_spec.rb": ctrl})
		if len(posTests) != 1 || !rubyHasUnknown(posTests[0], "custom matcher") {
			t.Errorf("custom matcher must emit unknown 'custom matcher', got %+v", posTests[0].Unknowns)
		}
		if len(ctrlTests) != 1 || rubyHasUnknown(ctrlTests[0], "custom matcher") {
			t.Errorf("core matcher must not emit 'custom matcher', got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("method_missing receiver stays unresolved", func(t *testing.T) {
		pos := `class Proxy
  def method_missing(name, *args)
    3
  end
end

RSpec.describe 'proxy' do
  it 'calls dynamic receiver' do
    p = Proxy.new
    expect(p.magic).to eq(3)
  end
end
`
		ctrl := `class Plain
  def magic
    3
  end
end

RSpec.describe 'plain' do
  it 'calls normal receiver' do
    p = Plain.new
    expect(p.magic).to eq(3)
  end
end
`
		posTests := withTables(t, fw.Builtin(), map[string]string{"proxy_spec.rb": pos})
		ctrlTests := withTables(t, fw.Builtin(), map[string]string{"proxy_spec.rb": ctrl})
		if len(posTests) != 1 || !rubyHasUnknown(posTests[0], "method_missing receiver") {
			t.Errorf("method_missing receiver must emit unknown, got %+v", posTests[0].Unknowns)
		}
		if len(ctrlTests) != 1 || rubyHasUnknown(ctrlTests[0], "method_missing receiver") {
			t.Errorf("plain receiver must not emit method_missing unknown, got %+v", ctrlTests[0].Unknowns)
		}
	})

	t.Run("untyped call reaches its arguments while other claims stand", func(t *testing.T) {
		src := `RSpec.describe 'untyped' do
  it 'preserves independent checks' do
    x = f(1)
    y = g(2)
    untyped_check(x, 3)
    expect(y).to eq(4)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"untyped_spec.rb": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 1 || tests[0].Checks[0].Operands[0].Name != "g" || tests[0].Checks[0].Operands[1].Raw != "4" {
			t.Errorf("independent check on g lost: %+v", tests[0].Checks)
		}
	})
}

func TestRubyCommonControls(t *testing.T) {
	t.Run("unrelated local method with same spelling", func(t *testing.T) {
		src := `require 'minitest/autorun'
class LocalSpellTest < Minitest::Test
  def assert_equal(a, b)
    a == b
  end

  def test_local
    assert_equal 3, f(1)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"local_test.rb": src})
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		if len(tests[0].Checks) != 0 {
			t.Errorf("locally shadowed assert_equal must not emit framework check, got %+v", tests[0].Checks)
		}
	})

	t.Run("shadowed expect handle", func(t *testing.T) {
		src := `RSpec.describe 'shadow' do
  it 'shadows expect' do
    expect = Object.new
    expect(f(1)).to eq(3)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"shadow_spec.rb": src})
		if len(tests) != 1 || !rubyHasUnknown(tests[0], "shadowed matcher") {
			t.Errorf("shadowed expect must emit unknown 'shadowed matcher', got %+v", tests[0].Unknowns)
		}
	})

	t.Run("skipped tests", func(t *testing.T) {
		cases := []struct {
			name string
			path string
			src  string
		}{
			{"xit", "s_spec.rb", "RSpec.describe 's' do\n  xit 'a' do\n    expect(1).to eq(1)\n  end\nend\n"},
			{"xdescribe", "s_spec.rb", "RSpec.xdescribe 's' do\n  it 'a' do\n    expect(1).to eq(1)\n  end\nend\n"},
			{"skip metadata", "s_spec.rb", "RSpec.describe 's' do\n  it 'a', skip: true do\n    expect(1).to eq(1)\n  end\nend\n"},
			{"pending body", "s_spec.rb", "RSpec.describe 's' do\n  it 'a' do\n    pending 'later'\n    expect(1).to eq(1)\n  end\nend\n"},
			{"minitest skip", "s_test.rb", "require 'minitest/autorun'\nclass STest < Minitest::Test\n  def test_a\n    skip 'later'\n    assert_equal 1, 1\n  end\nend\n"},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				tests := withTables(t, fw.Builtin(), map[string]string{tc.path: tc.src})
				if len(tests) != 1 || !tests[0].Skipped {
					t.Errorf("%s: got tests=%d skipped=%v, want 1 skipped test", tc.name, len(tests), len(tests) > 0 && tests[0].Skipped)
				}
			})
		}
	})

	t.Run("untracked superclass stays unknown", func(t *testing.T) {
		src := `require 'minitest/autorun'
class ChildTest < RemoteBaseTest
  def test_check
    assert_equal 3, f(1)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"child_test.rb": src})
		if len(tests) != 1 || !rubyHasUnknown(tests[0], "inherited setup") {
			t.Errorf("untracked superclass must emit 'inherited setup', got %+v", tests[0].Unknowns)
		}
	})

	t.Run("dynamic declared rows stay unknown", func(t *testing.T) {
		src := `RSpec.describe 'dyn' do
  fetch_rows().each do |a, b|
    it 'checks' do
      expect(f(a)).to eq(b)
    end
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"dyn_spec.rb": src})
		if len(tests) != 1 || len(tests[0].Unknowns) == 0 {
			t.Errorf("dynamic rows must stay unknown, got %+v", tests)
		}
	})

	t.Run("fatal check followed by unreachable check", func(t *testing.T) {
		src := `require 'minitest/autorun'
class FatalFollowTest < Minitest::Test
  def test_stops
    flunk "boom"
    assert_equal 3, f(1)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"fatal_follow_test.rb": src})
		if len(tests) != 1 || len(tests[0].Paths) == 0 || hasPathWithEqualCheck(tests) {
			t.Errorf("check after flunk must be unreachable, got paths=%+v", tests[0].Paths)
		}
	})

	t.Run("wrapper that swaps or drops arguments", func(t *testing.T) {
		src := `require 'minitest/autorun'
class WrapperTest < Minitest::Test
  def check_swapped(actual, expected)
    assert_equal expected, actual
  end

  def check_dropped(actual, expected)
    assert_equal expected, expected
  end

  def test_swapped
    check_swapped(f(1), 3)
  end

  def test_dropped
    check_dropped(f(1), 3)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"wrapper_test.rb": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if len(tests[0].Checks) != 1 || tests[0].Checks[0].Operands[0].Name != "f" || tests[0].Checks[0].Operands[1].Raw != "3" {
			t.Errorf("swapped wrapper check = %+v, want equal(actual=f, expected=3)", tests[0].Checks)
		}
		if len(tests[1].Checks) != 1 || tests[1].Checks[0].Operands[0].Raw != "3" || tests[1].Checks[0].Operands[1].Raw != "3" {
			t.Errorf("dropped wrapper check = %+v, want equal(3, 3)", tests[1].Checks)
		}
	})

	t.Run("unresolved subject and mixin subject override", func(t *testing.T) {
		src := `RSpec.describe 'cross' do
  subject { f(1) }
  context 'with mixin' do
    include ExternalSubjectOverride
    it 'reads subject' do
      expect(subject).to eq(3)
    end
  end
  context 'without local subject' do
    it 'reads implicit subject' do
      expect(subject).to eq(3)
    end
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"mixin_spec.rb": src})
		if len(tests) != 2 {
			t.Fatalf("got %d tests, want 2", len(tests))
		}
		if !rubyHasUnknown(tests[0], "inherited setup") {
			t.Errorf("mixin subject override must emit 'inherited setup', got %+v", tests[0].Unknowns)
		}
		// Second context inherits outer local subject { f(1) } with no mixin.
		if len(tests[1].Unknowns) != 0 || tests[1].Checks[0].Operands[0].Name != "f" {
			t.Errorf("outer subject control = unknowns=%+v checks=%+v", tests[1].Unknowns, tests[1].Checks)
		}
	})

	t.Run("require_relative helper and renamed require", func(t *testing.T) {
		src := `require_relative 'my_helper'
describe 'renamed' do
  it 'checks without rspec require' do
    expect(f(1)).to eq(3)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{
			"my_helper.rb":    "def helper_val; 3; end\n",
			"renamed_spec.rb": src,
		})
		if len(tests) != 1 || tests[0].Framework != "ruby-test" {
			t.Fatalf("got tests=%d fw=%q, want 1 ruby-test", len(tests), tests[0].Framework)
		}
		if !hasEqualCallLiteral(tests, "f", "3") {
			t.Errorf("expect(f(1)).to eq(3) should still bind via global expect")
		}
	})

	t.Run("minitest delta tolerance emits allclose with explicit or omitted delta and epsilon stays condition", func(t *testing.T) {
		deltaSrc := `require 'minitest/autorun'
class DeltaTest < Minitest::Test
  def test_delta
    assert_in_delta 3.0, f(1), 0.1
  end
  def test_default_delta
    assert_in_delta 3.0, f(1)
  end
  def test_epsilon
    assert_in_epsilon 3.0, f(1), 0.1
  end
  def test_exact
    assert_equal 3.0, f(1)
  end
end
`
		tests := withTables(t, fw.Builtin(), map[string]string{"delta_test.rb": deltaSrc})
		if len(tests) != 4 {
			t.Fatalf("got %d tests, want 4", len(tests))
		}
		if len(tests[0].Checks) != 1 || tests[0].Checks[0].Kind != "allclose" || len(tests[0].Checks[0].Operands) != 3 {
			t.Fatalf("assert_in_delta checks = %+v, want allclose with 3 operands", tests[0].Checks)
		}
		ops := tests[0].Checks[0].Operands
		if ops[0].Name != "f" || ops[1].Raw != "3.0" || ops[2].Raw != "0.1" {
			t.Errorf("assert_in_delta operands = [%s, %s, %s], want [f, 3.0, 0.1]", ops[0].Name, ops[1].Raw, ops[2].Raw)
		}
		if len(tests[1].Checks) != 1 || tests[1].Checks[0].Kind != "allclose" || len(tests[1].Checks[0].Operands) != 2 {
			t.Fatalf("omitted-delta assert_in_delta checks = %+v, want allclose with 2 operands (not equal or fabricated tolerance)", tests[1].Checks)
		}
		dops := tests[1].Checks[0].Operands
		if dops[0].Name != "f" || dops[1].Raw != "3.0" {
			t.Errorf("omitted-delta assert_in_delta operands = [%s, %s], want [f, 3.0]", dops[0].Name, dops[1].Raw)
		}
		if len(tests[2].Checks) != 1 || tests[2].Checks[0].Kind != "condition" {
			t.Errorf("assert_in_epsilon checks = %+v, want condition (not equal or abs allclose)", tests[2].Checks)
		}
		if len(tests[3].Checks) != 1 || tests[3].Checks[0].Kind != "equal" || len(tests[3].Checks[0].Operands) != 2 {
			t.Errorf("assert_equal checks = %+v, want equal with 2 operands", tests[3].Checks)
		}

		specSrc := `require 'minitest/spec'
describe 'delta' do
  it 'uses must_be_within_delta' do
    _(f(1)).must_be_within_delta 3.0, 0.1
  end
  it 'uses omitted must_be_within_delta' do
    _(f(1)).must_be_within_delta 3.0
  end
  it 'keeps must_be_within_epsilon separate' do
    _(f(1)).must_be_within_epsilon 3.0, 0.1
  end
end
`
		specTests := withTables(t, fw.Builtin(), map[string]string{"delta_spec.rb": specSrc})
		if len(specTests) != 3 {
			t.Fatalf("got %d minitest/spec tests, want 3", len(specTests))
		}
		if len(specTests[0].Checks) != 1 || specTests[0].Checks[0].Kind != "allclose" || len(specTests[0].Checks[0].Operands) != 3 {
			t.Fatalf("must_be_within_delta checks = %+v, want allclose with 3 operands", specTests[0].Checks)
		}
		sops := specTests[0].Checks[0].Operands
		if sops[0].Name != "f" || sops[1].Raw != "3.0" || sops[2].Raw != "0.1" {
			t.Errorf("must_be_within_delta operands = [%s, %s, %s], want [f, 3.0, 0.1]", sops[0].Name, sops[1].Raw, sops[2].Raw)
		}
		if len(specTests[1].Checks) != 1 || specTests[1].Checks[0].Kind != "allclose" || len(specTests[1].Checks[0].Operands) != 2 {
			t.Fatalf("omitted must_be_within_delta checks = %+v, want allclose with 2 operands", specTests[1].Checks)
		}
		if len(specTests[2].Checks) != 1 || specTests[2].Checks[0].Kind != "condition" {
			t.Errorf("must_be_within_epsilon checks = %+v, want condition", specTests[2].Checks)
		}
	})
}
