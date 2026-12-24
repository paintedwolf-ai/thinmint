package main

import "fmt"

func universalPairs() []rulePair {
	var pairs []rulePair
	add := func(path, body, guard string) {
		pairs = append(pairs, rulePair{"T625", path, "", fmt.Sprintf(body, ""), fmt.Sprintf(body, guard)})
	}
	add("test_every.py", "from lib import fetch\ndef test_every():\n    rows=fetch()\n    %sassert all(row > 0 for row in rows)\n", "assert len(rows)>0\n    ")
	add("every_test.go", `package p
import (
	"slices"
	"testing"
)
func TestEvery(t *testing.T){ rows:=fetch(); %s if slices.ContainsFunc(rows, func(row int) bool {return row<1}) { t.Fatal() } }`, "if len(rows)==0 {t.Fatal()};")
	return append(pairs,
		rulePair{"T625", "test_negative_any.py", "", "from lib import fetch\ndef test_rows():\n    assert not any(row < 1 for row in fetch())\n", "from lib import fetch\ndef test_rows():\n    assert any(row < 1 for row in fetch())\n"},
		rulePair{"T625", "test_range.py", "", "def test_range():\n    assert all(x for x in range(1,1))\n", "def test_range():\n    assert all(x for x in range(1,2))\n"},
	)
}
