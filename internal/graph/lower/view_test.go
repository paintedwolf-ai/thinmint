package lower

import "testing"

func TestRangeViewStorage(t *testing.T) {
	const setup = "data:=[]bool{false,false}\n"
	for _, c := range []struct{ action, read, want string }{
		{"tail:=data[1:]; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; tail[0]=false; data[1]=true", "tail[0]", maybe},
		{"tail:=data[1:]; data[1]=false; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; tail[0]=false; alias:=data; alias[1]=true", "tail[0]", maybe},
		{"left:=data[1:]; right:=data[1:]; left[0]=false; right[0]=true", "left[0]", maybe},
		{"all:=data[:2]; tail:=all[1:]; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:2:2]; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; _=tail[0]", "data[1]", always},
		{"other:=[]bool{false,false}; tail:=other[1:]; tail[0]=true", "data[1]", always},
		{"saved:=data[1]; tail:=data[1:]; tail[0]=true", "saved", always},
		{"tail:=data[1:]; data=[]bool{false,false}; tail[0]=true", "data[1]", always},
		{"tail:=data[1:]; tail[0]=true; data[1]=true", "data[1]", never},
		{"alias:=data; alias[1]=true", "data[1]", never},
	} {
		body := setup + c.action + "\nif !" + c.read + " {return}"
		if got := returned(testOf(t, "go", body, "")); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
	for _, c := range []struct{ source, index, want string }{{"data[1:]", "0", always}, {"data", "1", never}} {
		body := "data=[False,False]\ntail=" + c.source + "\ntail[" + c.index + "]=True\nif not data[1]: return"
		if got := returned(testOf(t, "py", body, "")); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestRangeViewWriters(t *testing.T) {
	for _, c := range []struct{ action, read string }{
		{"Fill(data[1:])", "data[1]"},
		{"tail:=data[1:]; tail[0]=false; Fill(data)", "tail[0]"},
	} {
		g := lowerFiles(t, map[string]string{
			"shop.go":      "package shop\nfunc Fill(x []bool) {for i:=range x {x[i]=true}}",
			"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T){ data:=[]bool{false,false};" + c.action + "; if !" + c.read + " {t.Fatal()} }",
		}, "shop_test.go")
		op := operationNamed(t, g, "Fill")
		if len(g.Checks) != 1 || len(g.Checks[0].Operands) != 1 {
			t.Fatalf("%s: expected a check on the element", c.action)
		}
		if v := g.Checks[0].Operands[0]; !v.Unknown || v.PossibleWriter != op {
			t.Errorf("%s: expected a possible write from Fill", c.action)
		}
	}
}

func TestRangeIndexStorage(t *testing.T) {
	for _, c := range []struct{ change, want string }{
		{"let tail=&mut data[1..]; tail[0]=true;", maybe},
		{"let mut other=[false,false]; let tail=&mut other[1..]; tail[0]=true;", always},
		{"data[1]=true;", never},
	} {
		src := "#[test] fn check(){ let mut data=[false,false]; " + c.change + " if !data[1] {return;} assert!(true); }"
		if got := returned(lowerFiles(t, map[string]string{"lib.rs": src}, "lib.rs")); got != c.want {
			t.Errorf("%s: %s, want %s", c.change, got, c.want)
		}
	}
}
