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
		{"tail:=data[1:]; tail[0]=true; data[1]=false; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; tail[0]=false; data[1]=true; data[1]=false", "tail[0]", maybe},
		{"tail:=data[1:]; if use {tail[0]=true}", "data[1]", maybe},
		{"tail:=data[1:]; tail[0]=false; if use {data[1]=true}", "tail[0]", maybe},
		{"other:=[]bool{false}; tail:=other; if use {tail=data[1:]}; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; change:=func(){tail[0]=true}; change()", "data[1]", maybe},
		{"tail:=data[1:]; if use {_=tail[0]}", "data[1]", always},
	} {
		body := setup + c.action + "\nif !" + c.read + " {return}"
		if got := returned(testOf(t, "go", body, "func enabled() bool\nvar use = enabled()")); got != c.want {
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
		{"all:=data[:]; tail:=all[1:]; Fill(tail)", "data[1]"},
		{"tail:=data[1:]; change:=func(){ Fill(tail) }; change()", "data[1]"},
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
		{"data[1]=false; let tail=&mut data[1..]; tail[0]=true;", maybe},
		{"data[1]=true;", never},
	} {
		src := "#[test] fn check(){ let mut data=[false,false]; " + c.change + " if !data[1] {return;} assert!(true); }"
		if got := returned(lowerFiles(t, map[string]string{"lib.rs": src}, "lib.rs")); got != c.want {
			t.Errorf("%s: %s, want %s", c.change, got, c.want)
		}
	}
}

func TestImmutableRange(t *testing.T) {
	const rest = "func consume(string)"
	g := testOf(t, "go", `text:="ab"
consume(text[1:])
if text!="ab" {return}`, rest)
	if got := returned(g); got != never {
		t.Errorf("passing a substring changed the text: %s", got)
	}
}

func TestOverloadedRangeIndex(t *testing.T) {
	const src = `struct Wrapper { flag: bool, data: [bool; 1] }
impl std::ops::Index<std::ops::RangeFull> for Wrapper {
    type Output = [bool];
    fn index(&self, _: std::ops::RangeFull) -> &[bool] { &self.data }
}
impl std::ops::IndexMut<std::ops::RangeFull> for Wrapper {
    fn index_mut(&mut self, _: std::ops::RangeFull) -> &mut [bool] { &mut self.data }
}
#[test]
fn check() {
    let mut outer=Wrapper {flag:false, data:[false]};
    let tail=&mut outer[..];
    tail[0]=true;
    if !outer.flag {return;}
    assert!(true);
}`
	if got := returned(lowerFiles(t, map[string]string{"lib.rs": src}, "lib.rs")); got != always {
		t.Errorf("a custom range became a view of the entire receiver: %s", got)
	}
}
