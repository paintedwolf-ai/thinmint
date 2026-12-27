package lower

import "testing"

func TestReturnedMembership(t *testing.T) {
	for _, tc := range []struct {
		files map[string]string
		path  string
		want  bool
	}{
		{map[string]string{
			"prod.go":       "package example\nimport \"slices\"\nvar list=[]int{1,2}\nfunc member(k int) bool {return slices.Contains(list,k)}",
			"items_test.go": "package example\nimport \"testing\"\nfunc TestItems(t *testing.T) {if !member(1){t.Fatal()}}",
		}, "items_test.go", true},
		{map[string]string{
			"prod.py":       "items = {1: ('label', False)}\ndef member(k):\n    _, found = items[k]\n    return found\n",
			"test_items.py": "from prod import member\ndef test_items():\n    assert not member(1)\n",
		}, "test_items.py", false},
		{map[string]string{
			"prod.py":      "items = [1,2]\ndef member(k):\n    k in items\n",
			"test_skip.py": "from prod import member\ndef test_items():\n    assert member(1) is None\n",
		}, "test_skip.py", false},
		{map[string]string{
			"prod.js":       "import { expect } from 'vitest'; const list=[1,2];export function member(k){return expect(list).toContain(k)}",
			"items.test.js": "import { member } from './prod'; test('items',()=>{member(1)})",
		}, "items.test.js", false},
	} {
		t.Run(tc.path, func(t *testing.T) {
			g := lowerFiles(t, tc.files, tc.path)
			if got := operationNamed(t, g, "member").Membership; (got != nil) != tc.want {
				t.Fatalf("membership %+v, want proved %v", got, tc.want)
			}
		})
	}
}
