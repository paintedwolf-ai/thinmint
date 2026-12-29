package frameworks

import (
	"reflect"
	"slices"
	"testing"
)

// TestTestifyMethods compares each method with the function of its name, which
// takes the handle first and has all other arguments one place further on.
func TestTestifyMethods(t *testing.T) {
	t.Parallel()
	rows := map[string]map[string][]*CheckRow{}
	for _, table := range Builtin().Tables() {
		rows[table.Name] = table.Checks
	}
	functions, methods := rows["testify"], rows["testify-methods"]
	if len(functions) == 0 || len(methods) == 0 {
		t.Fatal("a table is missing")
	}
	if _, ok := functions["WithinDuration"]; !ok {
		t.Fatal("testify table is missing WithinDuration")
	}
	for name, row := range functions {
		if name == "New" {
			continue // it makes the object that has the methods
		}
		method, ok := methods[name]
		if !ok || len(row) != 1 || len(method) != 1 {
			t.Errorf("%s has %d rows as a function and %d as a method", name, len(row), len(method))
			continue
		}
		handles := 0
		for _, op := range row[0].Operands {
			if op.Role != AsHandle {
				continue
			}
			handles++
			if !reflect.DeepEqual(op.At, []Source{{From: "argument", Position: 0}}) {
				t.Errorf("%s handle operand is at %+v, want argument 0", name, op.At)
			}
		}
		if handles != 1 {
			t.Errorf("%s has %d handle operands, want exactly 1", name, handles)
		}
		if want := withoutHandle(*row[0]); !reflect.DeepEqual(want, *method[0]) {
			t.Errorf("%s as a method is\n%+v\nand as a function without the handle\n%+v", name, *method[0], want)
		}
	}
	for name := range methods {
		if _, ok := functions[name]; !ok {
			t.Errorf("%s is only a method", name)
		}
	}
}

func withoutHandle(row CheckRow) CheckRow {
	row.Subject = moved(row.Subject)
	row.Operands = slices.DeleteFunc(slices.Clone(row.Operands), func(o Operand) bool { return o.Role == AsHandle })
	for i := range row.Operands {
		row.Operands[i].At = moved(row.Operands[i].At)
	}
	return row
}

func moved(at []Source) []Source {
	at = slices.Clone(at)
	for i := range at {
		if at[i].From == "argument" || at[i].From == "rest" {
			at[i].Position--
		}
	}
	return at
}
