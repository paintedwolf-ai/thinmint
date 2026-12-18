package graph

import (
	"fmt"
	"testing"
)

func TestRowAccessOutsideOrdinaryArguments(t *testing.T) {
	for _, c := range []struct{ path, used, idle string }{
		{"title.test.ts", "it.each(['x','y'])('case %s', (key)=>{expect(ok).toBe(true)})", "it.each(['x','y'])('case %%s', (key)=>{expect(ok).toBe(true)})"},
		{"test_rows.py", "import pytest\n@pytest.mark.parametrize('key', ['x','y'])\ndef test_keys(key):\n    assert f'/dir/{key}' == expected\n", "import pytest\n@pytest.mark.parametrize('key', ['x','y'])\ndef test_keys(key):\n    assert '/dir/{key}' == expected\n"},
		{"rows.test.ts", "it.each(['x','y'])('case', (key:string)=>{expect(`/dir/${key}`).toBe(expected)})", "it.each(['x','y'])('case', (key:string)=>{expect('/dir/${key}').toBe(expected)})"},
		{"rows.test.tsx", "it.each(['x','y'])('case', key=>{expect(<View value={key}/>).toBe(expected)})", "it.each(['x','y'])('case', key=>{expect(<View value='key'/>).toBe(expected)})"},
		{"rows.test.js", "it.each(['x','y'])('case', key=>{expect(build({key})).toBe(expected)})", "it.each(['x','y'])('case', key=>{expect(build({key:0})).toBe(expected)})"},
	} {
		t.Run(c.path, func(t *testing.T) {
			for i, src := range []string{c.used, c.idle} {
				ts := tests(t, map[string]string{c.path: src})
				if len(ts) != 2 {
					t.Fatalf("rows: %d", len(ts))
				}
				for _, row := range ts {
					if len(row.Parameters) != 1 || row.Parameters[0].Unknown || row.Parameters[0].Used != (i == 0) {
						t.Fatalf("source %s: %+v", src, row)
					}
				}
			}
		})
	}
}

func TestGoTableSelectorReferences(t *testing.T) {
	const fixture = `package p
func TestRows(t *testing.T){
 for _,r:=range []struct{name string; code int; unused int}{{name:"row",code:1,unused:2}}{
 t.Run(r.name,func(t *testing.T){ %s })
 }
}`
	for _, c := range []struct {
		body string
		use  paramUse
	}{
		{"t.Cleanup(configure(r.code))", paramReferenced},
		{"if (Option{Code:r.code}).Enabled(){t.Fatal()}", paramReferenced},
		{"t.Run(\"nested\",func(t *testing.T){if r.code==0{t.Fatal()}})", paramReferenced},
		{"alias:=r.code; store(&alias)", paramReferenced},
		{"t.Log(\"r.code\") // r.code\n", paramAbsent},
		{"alias:=r; store(alias)", paramOpaque},
		{"store(&r)", paramOpaque},
	} {
		rows := tests(t, map[string]string{"a_test.go": fmt.Sprintf(fixture, c.body)})
		var found bool
		for _, row := range rows {
			if len(row.Parameters) == 0 {
				continue
			}
			found = true
			name, code, idle := row.Parameters[0], row.Parameters[1], row.Parameters[2]
			if c.use == paramOpaque {
				if !code.Unknown || !idle.Unknown || !row.Incomplete() {
					t.Errorf("escaped record treated as resolved: %s", c.body)
				}
			} else if !name.Used || code.Used != (c.use == paramReferenced) || code.Unknown || idle.Used || idle.Unknown {
				t.Errorf("%s: code %+v idle %+v", c.body, code, idle)
			}
		}
		if !found {
			t.Errorf("no table for %s", c.body)
		}
	}
}

func TestIndirectRowBindingsStayUnknown(t *testing.T) {
	for path, src := range map[string]string{
		"test_rows.py": "import pytest\n@pytest.mark.parametrize('db', [1,2], indirect=True)\ndef test_data(request):\n    assert request.getfixturevalue('db')\n",
		"rows.test.ts": "it.each([{value:1},{value:2}])('data', ({value})=>{expect(value).toBe(1)})",
	} {
		rows := tests(t, map[string]string{path: src})
		if len(rows) != 2 {
			t.Fatalf("%s: %d rows", path, len(rows))
		}
		for _, row := range rows {
			if !row.Incomplete() || len(row.Parameters) != 1 || !row.Parameters[0].Unknown {
				t.Fatalf("%s: unresolved binding treated as known: %+v", path, row)
			}
		}
	}
}
