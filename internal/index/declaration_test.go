package index

import "testing"

func TestDeclarationHash(t *testing.T) {
	for name, c := range map[string]struct{ path, before, same, other string }{
		"python": {
			path:   "test_price.py",
			before: "def test_price():\n    assert rate(1) == 2\n",
			same:   "import os\n\n\ndef test_price():\n    # the rate\n    assert rate( 1 )  ==  2\n",
			other:  "def test_price():\n    assert rate(1) == 3\n",
		},
		"python mark": {
			path:   "test_price.py",
			before: "import pytest\n\n@pytest.mark.parametrize('n', [1])\ndef test_price(n):\n    assert rate(n) == 2\n",
			same:   "import pytest\n\n@pytest.mark.parametrize(\n    'n',\n    [1],\n)\ndef test_price(n):\n    assert rate(n) == 2\n",
			other:  "import pytest\n\n@pytest.mark.parametrize('n', [4])\ndef test_price(n):\n    assert rate(n) == 2\n",
		},
		"go": {
			path:   "price_test.go",
			before: "package shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) {\n\tif Rate(1) != 2 {\n\t\tt.Fatal(\"rate\")\n\t}\n}\n",
			same:   "package shop\n\nimport \"testing\"\n\nvar unused = 1\n\nfunc TestPrice(t *testing.T) {\n\t// the rate\n\tif Rate(1) != 2 { t.Fatal(\"rate\") }\n}\n",
			other:  "package shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) {\n\tif Rate(1) != 3 {\n\t\tt.Fatal(\"rate\")\n\t}\n}\n",
		},
		"python assertion in a comment": {
			path:   "test_price.py",
			before: "def test_price():\n    assert rate(1) == 2\n    assert rate(2) == 4\n",
			same:   "def test_price():\n    assert rate(1) == 2\n    # and twice\n    assert rate(2) == 4\n",
			other:  "def test_price():\n    assert rate(1) == 2\n    # assert rate(2) == 4\n",
		},
		"go assertion in a comment": {
			path:   "price_test.go",
			before: "package shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) {\n\trate := Rate(1)\n\tif rate != 2 {\n\t\tt.Fatal(rate)\n\t}\n}\n",
			same:   "package shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) {\n\trate := Rate(1)\n\tif rate != 2 { // not one\n\t\tt.Fatal(rate)\n\t}\n}\n",
			other:  "package shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) {\n\trate := Rate(1)\n\t// if rate != 2 {\n\t//\tt.Fatal(rate)\n\t// }\n}\n",
		},
		"go build line": {
			path:   "price_test.go",
			before: "//go:build linux\n\npackage shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) { t.Fatal(Rate(1)) }\n",
			same:   "// Prices.\n\n//go:build linux\n\npackage shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) { t.Fatal(Rate(1)) }\n",
			other:  "//go:build linux && slow\n\npackage shop\n\nimport \"testing\"\n\nfunc TestPrice(t *testing.T) { t.Fatal(Rate(1)) }\n",
		},
		"go example output": {
			path:   "price_test.go",
			before: "package shop\n\nimport \"fmt\"\n\nfunc ExampleRate() {\n\tfmt.Println(Rate(1))\n\t// Output: 2\n}\n",
			same:   "package shop\n\nimport \"fmt\"\n\n// ExampleRate shows a price.\nfunc ExampleRate() {\n\tfmt.Println(Rate(1))\n\t// Output: 2\n}\n",
			other:  "package shop\n\nimport \"fmt\"\n\nfunc ExampleRate() {\n\tfmt.Println(Rate(1))\n\t// Output: 3\n}\n",
		},
		"php doc tag": {
			path:   "PriceTest.php",
			before: "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass PriceTest extends TestCase {\n    /** @group fast */\n    public function testPrice() { $this->assertSame(2, rate(1)); }\n}\n",
			same:   "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass PriceTest extends TestCase {\n\n    /** @group fast */\n    public function testPrice() { /* the rate */ $this->assertSame(2, rate(1)); }\n}\n",
			other:  "<?php\nuse PHPUnit\\Framework\\TestCase;\nclass PriceTest extends TestCase {\n    /** @requires OS Linux */\n    public function testPrice() { $this->assertSame(2, rate(1)); }\n}\n",
		},
		"not parsed": {
			path:   "test_price.py",
			before: "def test_price():\n    assert rate(1) == 2\n    assert ((1\n",
			same:   "\ndef test_price():\n    assert rate(1) == 2\n    assert ((1\n",
			other:  "def test_price():\n    assert rate(1) == 2\n    assert ((3\n",
		},
	} {
		t.Run(name, func(t *testing.T) {
			hash := func(text string) [32]byte {
				tests := facts(revision(t, files{c.path: text}, nil, nil), c.path)
				if len(tests) != 1 {
					t.Fatalf("%d tests in %q", len(tests), text)
				}
				return tests[0].DeclarationHash
			}
			before := hash(c.before)
			if before == ([32]byte{}) {
				t.Error("no hash")
			}
			if hash(c.same) != before {
				t.Error("comments, layout or place change the hash")
			}
			if hash(c.other) == before {
				t.Error("an edit does not change the hash")
			}
		})
	}
}
