package main

import "fmt"

func universalPairs() []rulePair {
	var pairs []rulePair
	add := func(path, body, guard string) {
		pairs = append(pairs, rulePair{"T625", path, "", fmt.Sprintf(body, ""), fmt.Sprintf(body, guard)})
	}
	add("test_every.py", "def test_every():\n    rows=fetch()\n    %sassert all(row > 0 for row in rows)\n", "assert len(rows)>0\n    ")
	add("every_test.go", `package p
import "slices"
func TestEvery(t *testing.T){ rows:=fetch(); %s if slices.ContainsFunc(rows, func(row int) bool {return row<1}) { t.Fatal() } }`, "if len(rows)==0 {t.Fatal()};")
	add("every.rs", `#[test] fn every(){let rows=fetch(); %s assert!(rows.iter().all(|x| *x>0));}`, "assert_ne!(rows.len(),0);")
	for _, ext := range []string{"js", "ts", "tsx"} {
		add("every.test."+ext, `test("every",()=>{const rows=fetch(); %s expect(rows.every(row=>row>0)).toBe(true)})`, "expect(rows.length).toBeGreaterThan(0);")
	}
	const bounds = "from lib import bump\ndef test_bounds():\n    x=bump(3)\n    assert x>0\n    assert x>=2\n    "
	const same = "from lib import bump\ndef test_left():\n    assert bump(3)==4\ndef test_right():\n    value=bump(3)\n    assert 4<=value\n    "
	return append(pairs,
		rulePair{"T625", "test_negative_any.py", "", "def test_rows():\n    assert not any(row < 1 for row in fetch())\n", "def test_rows():\n    assert any(row < 1 for row in fetch())\n"},
		rulePair{"T625", "negative.test.ts", "", `test("rows",()=>{expect(fetch().some(x=>x < 1)).toBe(false)})`, `test("rows",()=>{expect(fetch().some(x=>x < 1)).toBe(true)})`},
		rulePair{"T625", "test_range.py", "", "def test_range():\n    assert all(x for x in range(1,1))\n", "def test_range():\n    assert all(x for x in range(1,2))\n"},
		rulePair{"T634", "test_dilution.py", "", bounds + "assert x>2\n", bounds + "assert x<7\n"},
		rulePair{"T642", "test_domain.py", "", same + "assert value<=4\n", same + "assert value<=5\n"},
	)
}
