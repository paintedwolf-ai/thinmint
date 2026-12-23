package graph

import (
	"testing"
)

func testSingle(t *testing.T, files map[string]string, testName string) *Test {
	t.Helper()
	idx := &Index{}
	for path, src := range files {
		if err := idx.Add(path, []byte(src)); err != nil {
			t.Fatalf("Add(%s): %v", path, err)
		}
	}
	var found *Test
	idx.Tests(nil, func(ts *Test) {
		if ts.Name == testName {
			found = ts
		}
	})
	if found != nil {
		return found
	}
	t.Fatalf("test %q not found", testName)
	return nil
}

func TestTF08PythonDoublesAndInteractions(t *testing.T) {
	t.Run("MagicMock chained interaction", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"app.py":      "def save(cart, store):\n    store.put(cart)\n",
			"test_app.py": "from unittest.mock import MagicMock, ANY\nfrom app import save\n\ndef test_save():\n    store = MagicMock()\n    save({'a': 1}, store)\n    store.put.assert_called_once_with(ANY)\n",
		}, "test_save")
		if len(ts.Checks) != 1 || ts.Checks[0].Kind != "interaction" {
			t.Fatalf("want 1 interaction check, got %+v", ts.Checks)
		}
		if len(ts.Checks[0].Operands) < 2 {
			t.Fatalf("want receiver and arg operands, got %+v", ts.Checks[0].Operands)
		}
		if !ts.Checks[0].Operands[0].Double || !ts.Checks[0].Operands[0].DoubleAutoMembers {
			t.Fatalf("expected auto-created double receiver, got %+v", ts.Checks[0].Operands[0])
		}
		if !ts.Checks[0].Operands[1].Wildcard {
			t.Fatalf("expected ANY operand to be wildcard, got %+v", ts.Checks[0].Operands[1])
		}
		for _, u := range ts.Unknowns {
			if u.Reason == "unresolved call" || u.Reason == "unresolved qualified call" {
				t.Fatalf("unexpected unresolved call unknown: %+v", u)
			}
		}
	})

	t.Run("AsyncMock assert_awaited family", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"test_async.py": "from unittest.mock import AsyncMock\n\nasync def test_awaited():\n    client = AsyncMock()\n    await client.fetch('url')\n    client.fetch.assert_awaited_once_with('url')\n",
		}, "test_awaited")
		if len(ts.Checks) != 1 || ts.Checks[0].Kind != "interaction" {
			t.Fatalf("want 1 interaction check, got %+v", ts.Checks)
		}
	})

	t.Run("local class MagicMock binds nothing", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"test_local.py": "class MagicMock:\n    pass\n\ndef test_local():\n    store = MagicMock()\n    assert store is not None\n",
		}, "test_local")
		if len(ts.Checks) != 1 {
			t.Fatalf("want 1 check, got %+v", ts.Checks)
		}
		if ts.Checks[0].Operands[0].Double {
			t.Fatalf("local class MagicMock must not bind as a double: %+v", ts.Checks[0].Operands[0])
		}
	})

	t.Run("fixture double stays unknown", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"test_fixture.py": "def test_fixture(store):\n    assert store.put is not None\n",
		}, "test_fixture")
		if len(ts.Checks) != 1 {
			t.Fatalf("want 1 check, got %+v", ts.Checks)
		}
		if ts.Checks[0].Operands[0].Double {
			t.Fatalf("fixture double must not bind as a double: %+v", ts.Checks[0].Operands[0])
		}
	})

	t.Run("spec and create_autospec do not auto-create members", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"test_spec.py": "from unittest.mock import MagicMock, create_autospec\n\nclass Store:\n    pass\n\ndef test_spec():\n    a = MagicMock(spec=Store)\n    b = create_autospec(Store)\n    assert a.put is not None\n    assert b.put is not None\n",
		}, "test_spec")
		if len(ts.Checks) != 2 {
			t.Fatalf("want 2 checks, got %+v", ts.Checks)
		}
		if ts.Checks[0].Operands[0].Double || ts.Checks[1].Operands[0].Double {
			t.Fatalf("spec/create_autospec members must not auto-create doubles: %+v %+v", ts.Checks[0].Operands[0], ts.Checks[1].Operands[0])
		}
	})

	t.Run("Python ANY in value check becomes present", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"app.py":      "def compute(x):\n    return x + 1\n",
			"test_any.py": "from unittest.mock import ANY\nfrom app import compute\n\ndef test_any():\n    assert compute(1) == ANY\n",
		}, "test_any")
		if len(ts.Checks) != 1 || ts.Checks[0].Kind != "present" || ts.Checks[0].Variant != "wildcard" {
			t.Fatalf("want present(wildcard) check, got %+v", ts.Checks)
		}
	})
}

func TestTF08WebDoublesAndWildcards(t *testing.T) {
	t.Run("object literal jest.fn interaction", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"app.ts":      "export function save(cart: any, store: any) { store.put(cart); }\n",
			"app.test.ts": "import { save } from './app';\n\ntest('save', () => {\n  const store = { put: jest.fn() };\n  save({ a: 1 }, store);\n  expect(store.put).toHaveBeenCalled();\n});\n",
		}, "save")
		if len(ts.Checks) != 1 || ts.Checks[0].Kind != "interaction" {
			t.Fatalf("want 1 interaction check, got %+v", ts.Checks)
		}
		if !ts.Checks[0].Operands[0].Double {
			t.Fatalf("expected store.put to inherit Double from jest.fn(), got %+v", ts.Checks[0].Operands[0])
		}
		for _, u := range ts.Unknowns {
			if u.Reason == "unresolved qualified call" {
				t.Fatalf("jest.fn() should not leave test unresolved: %+v", u)
			}
		}
	})

	t.Run("expect.anything and empty toMatchObject downgrade to present", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"app.ts":      "export function make(x: number) { return { x }; }\n",
			"app.test.ts": "import { make } from './app';\n\ntest('weak', () => {\n  const r = make(1);\n  expect(r).toEqual(expect.anything());\n  expect(r).toEqual(expect.any(Object));\n  expect(r).toMatchObject({});\n  expect(r).toMatchObject({ x: 1 });\n});\n",
		}, "weak")
		if len(ts.Checks) != 4 {
			t.Fatalf("want 4 checks, got %+v", ts.Checks)
		}
		if ts.Checks[0].Kind != "present" || ts.Checks[0].Variant != "wildcard" {
			t.Fatalf("check 0 want present(wildcard), got %+v", ts.Checks[0])
		}
		if ts.Checks[1].Kind != "present" || ts.Checks[1].Variant != "wildcard" {
			t.Fatalf("check 1 want present(wildcard), got %+v", ts.Checks[1])
		}
		if ts.Checks[2].Kind != "present" || ts.Checks[2].Variant != "empty_pattern" {
			t.Fatalf("check 2 want present(empty_pattern), got %+v", ts.Checks[2])
		}
		if ts.Checks[3].Kind != "subset" {
			t.Fatalf("check 3 control want subset, got %+v", ts.Checks[3])
		}
	})

	t.Run("interaction with wildcard keeps interaction kind", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"app.test.ts": "test('wild', () => {\n  const fn = vi.fn();\n  fn(1);\n  expect(fn).toHaveBeenCalledWith(expect.anything());\n});\n",
		}, "wild")
		if len(ts.Checks) != 1 || ts.Checks[0].Kind != "interaction" {
			t.Fatalf("want interaction check, got %+v", ts.Checks)
		}
		if len(ts.Checks[0].Operands) < 2 || !ts.Checks[0].Operands[1].Wildcard {
			t.Fatalf("want wildcard operand on interaction check, got %+v", ts.Checks[0].Operands)
		}
	})
}

func TestHelperDoubleConfiguration(t *testing.T) {
	ts := testSingle(t, map[string]string{
		"test_helper_mock.py": "from unittest.mock import MagicMock\n\ndef make_client():\n    client = MagicMock()\n    client.fetch.return_value = 42\n    return client\n\ndef test_uses_helper():\n    c = make_client()\n    assert c.fetch() == 42\n",
	}, "test_uses_helper")
	if len(ts.Checks) != 1 {
		t.Fatalf("want 1 check, got %+v", ts.Checks)
	}
}

func TestMockitoUncertaintyControls(t *testing.T) {
	hasUnknownAtLine := func(ts *Test, line int) bool {
		for _, u := range ts.Unknowns {
			if u.Site.Line == line {
				return true
			}
		}
		return false
	}

	t.Run("mock with CALLS_REAL_METHODS preserves unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"RealTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nclass RealTest {\n  @Test void realMethods() {\n    var store = mock(Store.class, CALLS_REAL_METHODS);\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "RealTest.realMethods")
		if !hasUnknownAtLine(ts, 6) {
			t.Fatalf("mock(Store.class, CALLS_REAL_METHODS) must preserve unresolved unknown at store.put (line 6), got %+v", ts.Unknowns)
		}
	})

	t.Run("factory.mock receiver preserves unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"FactoryTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nclass FactoryTest {\n  @Test void fromFactory() {\n    var store = factory.mock(Store.class);\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "FactoryTest.fromFactory")
		if !hasUnknownAtLine(ts, 6) {
			t.Fatalf("factory.mock() must preserve unresolved unknown at store.put (line 6), got %+v", ts.Unknowns)
		}
	})

	t.Run("spy call preserves unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"SpyTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nclass SpyTest {\n  @Test void spied() {\n    var store = spy(new RealStore());\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "SpyTest.spied")
		if !hasUnknownAtLine(ts, 6) {
			t.Fatalf("spy() call must preserve unresolved unknown at store.put (line 6), got %+v", ts.Unknowns)
		}
	})

	t.Run("user helper returning double preserves unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"UserTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nclass UserTest {\n  @Test void user() {\n    var store = makeStore();\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "UserTest.user")
		if !hasUnknownAtLine(ts, 6) {
			t.Fatalf("user helper receiver call must preserve unresolved unknown at store.put (line 6), got %+v", ts.Unknowns)
		}
	})

	t.Run("local static mock method shadows Mockito wildcard import", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"ShadowTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nclass ShadowTest {\n  static Store mock(Class<Store> c) { return new RealStore(); }\n  @Test void shadowed() {\n    var store = mock(Store.class);\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "ShadowTest.shadowed")
		if !hasUnknownAtLine(ts, 7) {
			t.Fatalf("local static mock() must shadow Mockito import and preserve unknown at store.put (line 7), got %+v", ts.Unknowns)
		}
	})

	t.Run("ambiguous static wildcard import preserves unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"AmbigTest.java": "import org.junit.jupiter.api.Test;\nimport static org.mockito.Mockito.*;\nimport static com.example.Doubles.*;\nclass AmbigTest {\n  @Test void ambig() {\n    var store = mock(Store.class);\n    store.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "AmbigTest.ambig")
		if !hasUnknownAtLine(ts, 7) {
			t.Fatalf("ambiguous static wildcard import must preserve unknown at store.put (line 7), got %+v", ts.Unknowns)
		}
	})

	t.Run("plain Mockito.mock and alias clear unresolved unknown at store.put", func(t *testing.T) {
		ts := testSingle(t, map[string]string{
			"PlainTest.java": "import org.junit.jupiter.api.Test;\nimport org.mockito.Mockito;\nimport static org.mockito.Mockito.verify;\nimport static org.mockito.Mockito.anyString;\nclass PlainTest {\n  @Test void plain() {\n    var store = Mockito.mock(Store.class);\n    var alias = store;\n    alias.put(\"a\");\n    verify(store).put(anyString());\n  }\n}\n",
		}, "PlainTest.plain")
		if hasUnknownAtLine(ts, 9) {
			t.Fatalf("plain Mockito.mock alias must not emit unresolved unknown at alias.put (line 9), got %+v", ts.Unknowns)
		}
	})

	t.Run("Kotlin local mock and CALLS_REAL_METHODS preserve unresolved unknown at store.put", func(t *testing.T) {
		tsLocal := testSingle(t, map[string]string{
			"ShadowTest.kt": "import kotlin.test.Test\nimport org.mockito.Mockito.*\nclass ShadowTest {\n  fun mock(c: Class<Store>): Store = RealStore()\n  @Test fun shadowed() {\n    val store = mock(Store::class.java)\n    store.put(\"a\")\n    verify(store).put(anyString())\n  }\n}\n",
		}, "ShadowTest.shadowed")
		if !hasUnknownAtLine(tsLocal, 7) {
			t.Fatalf("Kotlin local mock() must shadow Mockito import and preserve unknown at store.put (line 7), got %+v", tsLocal.Unknowns)
		}
		tsReal := testSingle(t, map[string]string{
			"RealTest.kt": "import kotlin.test.Test\nimport org.mockito.Mockito.*\nclass RealTest {\n  @Test fun realMethods() {\n    val store = mock(Store::class.java, CALLS_REAL_METHODS)\n    store.put(\"a\")\n    verify(store).put(anyString())\n  }\n}\n",
		}, "RealTest.realMethods")
		if !hasUnknownAtLine(tsReal, 6) {
			t.Fatalf("Kotlin mock(..., CALLS_REAL_METHODS) must preserve unknown at store.put (line 6), got %+v", tsReal.Unknowns)
		}
	})
}
