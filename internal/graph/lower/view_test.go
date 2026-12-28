package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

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
		{"tail:=data[1:]; tail=[]bool{false}; tail[0]=true", "data[1]", always},
		{"tail:=data[1:]; if use {_=tail[0]}", "data[1]", always},
		{"tail:=data[1:]; if use {data[0]=true}; tail[0]=true", "data[1]", maybe},
		{"tail:=data[1:]; alias:=data; if use {data[0]=true}; tail[0]=true", "alias[1]", maybe},
		{"tail:=data[1:]; alias:=data; if use {alias=[]bool{false,false}}; tail[0]=true", "alias[1]", maybe},
		{"if use {tail:=data[1:]; tail[0]=true}", "data[1]", maybe},
		{"tail:=data[1:]; other:=[]bool{false,false}; if use {data=other} else {data=other}; tail[0]=true", "data[1]", always},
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
		{"let span=1..; let tail=&mut data[span]; tail[0]=true;", maybe},
		{"let mut other=[false,false]; let tail=&mut other[1..]; tail[0]=true;", always},
		{"let mut other=[false,false]; let span=1..; let tail=&mut other[span]; tail[0]=true;", always},
		{"data[1]=false; let tail=&mut data[1..]; tail[0]=true;", maybe},
		{"let i=1; data[i]=true;", never},
		{"data[1]=true;", never},
	} {
		src := "#[test] fn check(){ let mut data=[false,false]; " + c.change + " if !data[1] {return;} assert!(true); }"
		if got := returned(lowerFiles(t, map[string]string{"lib.rs": src}, "lib.rs")); got != c.want {
			t.Errorf("%s: %s, want %s", c.change, got, c.want)
		}
	}
}

func TestFixedArrayOverwriteInvalidatesViews(t *testing.T) {
	const rest = "func incoming() [2]bool"
	for _, c := range []struct{ name, body, want string }{
		{
			name: "fixed array overwrite after tail write invalidates view",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; tail[0]=false; data=[2]bool{false,true}; if !tail[0] {return}",
			want: maybe,
		},
		{
			name: "fixed array overwrite keeps view linked for subsequent tail write",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; data=[2]bool{false,false}; tail[0]=true; if !data[1] {return}",
			want: maybe,
		},
		{
			name: "slice header rebind detaches from prior view",
			body: "data:=[]bool{false,false}; tail:=data[1:]; tail[0]=false; data=[]bool{false,true}; if !tail[0] {return}",
			want: always,
		},
		{
			name: "copy from other array preserves other view group",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; other:=[2]bool{false,false}; otherTail:=other[1:]; data=other; _=tail; otherTail[0]=true; if !other[1] {return}",
			want: maybe,
		},
		{
			name: "copy from other array keeps destination independent of other view",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; other:=[2]bool{false,false}; otherTail:=other[1:]; data=other; _=tail; otherTail[0]=true; if !data[1] {return}",
			want: always,
		},
		{
			name: "copy from other array keeps destination linked to own view",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; other:=[2]bool{false,false}; otherTail:=other[1:]; data=other; _=otherTail; tail[0]=true; if !data[1] {return}",
			want: maybe,
		},
		{
			name: "copy from other array keeps other independent of destination view",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; other:=[2]bool{false,false}; otherTail:=other[1:]; data=other; _=otherTail; tail[0]=true; if !other[1] {return}",
			want: always,
		},
		{
			name: "overwrite from unknown caller array invalidates prior view without false certainty",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; tail[0]=false; data=incoming(); if !tail[0] {return}",
			want: maybe,
		},
		{
			name: "overwrite from unknown caller array leaves destination element unknown",
			body: "data:=[2]bool{false,false}; tail:=data[1:]; data=incoming(); _=tail; if !data[1] {return}",
			want: maybe,
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := testOf(t, "go", c.body, rest)
			if len(g.Paths) == 0 {
				t.Fatalf("empty paths for %s", c.body)
			}
			if got := returned(g); got != c.want {
				t.Errorf("%s: %s, want %s", c.body, got, c.want)
			}
		})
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

func TestEarlierRangeResult(t *testing.T) {
	for _, action := range []string{"consume(result)", "consume(result[1:])", "result[1:][0]=1"} {
		g := lowerFiles(t, map[string]string{
			"shop.go":      "package shop\nfunc Encode() []byte {return []byte{0,0}}",
			"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T){ result:=Encode(); if result==nil { t.Fatal() }; " + action + "}\nfunc consume([]byte)",
		}, "shop_test.go")
		op := operationNamed(t, g, "Encode")
		if len(op.Results) != 1 || op.Results[0].Mutated != (action == "result[1:][0]=1") {
			t.Errorf("%s: unexpected change to Encode result", action)
		}
	}
}

func TestRangeElementFields(t *testing.T) {
	const rest = "type Item struct{ Price int }"
	const setup = "data:=[]Item{{Price:1},{Price:2}}; tail:=data[1:]; "
	for _, c := range []struct{ action, read, want string }{
		{"tail[0].Price=5", "data[1].Price", maybe},
		{"tail[0].Price=5; tail[0].Price=6", "data[1].Price", maybe},
		{"nested:=tail[:]; nested[0].Price=5", "data[1].Price", maybe},
		{"saved:=data[1].Price; tail[0].Price=5", "saved", always},
		{"other:=Item{Price:2}; tail[0].Price=5", "other.Price", always},
		{"_=tail[0].Price", "data[1].Price", always},
	} {
		body := setup + c.action + "; if " + c.read + "==2 {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestRangeRecordWrittenThroughBase(t *testing.T) {
	const rest = "type Item struct{ Price int }"
	const setup = "data:=[]Item{{Price:1},{Price:2}}; tail:=data[1:]; tail[0].Price=2; "
	for _, action := range []string{"data[1].Price=5", "tail[0].Price=5"} {
		body := setup + action + "; if tail[0].Price==2 {return}"
		if got := returned(testOf(t, "go", body, rest)); got == always {
			t.Errorf("%s: the old field still decides the branch", body)
		}
	}
}

func TestBackingResultAfterViewWrite(t *testing.T) {
	for _, before := range []string{"", "tail[0]=true;", "data[0]=true;", "data[0]=true;tail[0]=false;", "if use {data[0]=true};", "if use {data[0]=true}; tail[0]=false;"} {
		g := lowerFiles(t, map[string]string{
			"shop.go":      "package shop\nvar use bool\nfunc Fill(x []bool) {for i:=range x {x[i]=true}}",
			"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T){ data:=[]bool{false,false}; tail:=data[1:]; " + before + " Fill(tail); if data==nil {t.Fatal()}; if !data[1] {t.Fatal()} }",
		}, "shop_test.go")
		op := operationNamed(t, g, "Fill")
		if len(g.Checks) != 2 {
			t.Fatalf("%s: expected whole and element checks", before)
		}
		for _, c := range g.Checks {
			if len(c.Operands) == 0 || !c.Operands[0].Unknown || c.Operands[0].PossibleWriter != op {
				t.Errorf("%s: %s misses the possible write", before, c.Kind)
			}
		}
	}
}

func TestWritesThroughIndexedReceiver(t *testing.T) {
	const rest = "type Item struct{ Price int }\nfunc Load() []Item"
	for _, source := range []string{"Load()", "[]Item{{Price:1},{Price:2}}"} {
		for _, c := range []struct{ write, read, want string }{
			{"tail[0].Price=2", "tail[0].Price", always},
			{"tail[0].Price=2; data[1].Price=5", "tail[0].Price", maybe},
			{"tail[0].Price=5; data[1].Price=2; tail[0].Price=6", "data[1].Price", maybe},
			{"tail[0].Price=2; data[1].Price++", "tail[0].Price", maybe},
			{"tail[0].Price=2; other:=Item{}; other.Price=5", "tail[0].Price", always},
		} {
			body := "data:=" + source + "; tail:=data[1:]; " + c.write + "; if " + c.read + "==2 {return}"
			if got := returned(testOf(t, "go", body, rest)); got != c.want {
				t.Errorf("%s: %s, want %s", body, got, c.want)
			}
		}
	}
}

func TestResultAfterPossibleRangeWrite(t *testing.T) {
	for _, arg := range []string{"result", "result[1:]"} {
		for _, body := range []string{"", " {return []byte{0,0}}"} {
			g := lowerFiles(t, map[string]string{
				"shop.go":      "package shop\nfunc Encode() []byte" + body,
				"shop_test.go": "package shop\nimport \"testing\"\nfunc TestA(t *testing.T){ result:=Encode(); consume(" + arg + "); if result==nil { t.Fatal() } }\nfunc consume([]byte)",
			}, "shop_test.go")
			op := operationNamed(t, g, "Encode")
			if len(op.Results) != 1 || len(g.Checks) != 1 || len(g.Checks[0].Operands) != 1 {
				t.Fatalf("%s: missing result or check", arg)
			}
			got := g.Checks[0].Operands[0]
			if (got == op.Results[0]) != (body == "") || got.Unknown != (body != "") {
				t.Errorf("%s: unexpected result after possible mutation of Encode()%s", arg, body)
			}
		}
	}
}

func TestRangeNestedRecord(t *testing.T) {
	const rest = "type Item struct{ Price int; Detail Tag }\ntype Tag struct{ Price int }\nfunc Fill(*Item)"
	const setup = "data:=[]Item{{Price:1},{Price:2,Detail:Tag{Price:2}}}; tail:=data[1:]; "
	for _, c := range []struct{ action, want string }{
		{"tail[0].Detail.Price=5", maybe},
		{"Fill(&tail[0])", maybe},
		{"_=tail[0].Detail.Price", always},
		{"other:=Item{}; other.Detail.Price=5; _=tail", always},
	} {
		body := setup + c.action + "; if data[1].Detail.Price==2 {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestWritesThroughStoredRow(t *testing.T) {
	const setup = "grid:=[][]bool{{false},{false}}; tail:=grid[1:]; "
	for _, c := range []struct{ write, read, want string }{
		{"tail[0][0]=true", "grid[1][0]", maybe},
		{"row:=tail[0]; row[0]=true", "grid[1][0]", maybe},
		{"tail[0][0]=false; grid[1][0]=true", "tail[0][0]", maybe},
		{"tail[0][0]=false; row:=grid[1]; row[0]=true", "tail[0][0]", maybe},
		{"row:=grid[1]; tail[0][0]=false; row[0]=true", "tail[0][0]", maybe},
		{"row:=grid[1]; tail[0][0]=false; row=[]bool{false}; row[0]=true", "tail[0][0]", always},
		{"row:=grid[1]; tail[0][0]=false; row[0]=true; tail[0][0]=false; row[0]=true", "tail[0][0]", maybe},
		{"row:=grid[1]; tail[0][0]=false; other:=[][]bool{{false}}; other[0][0]=true; _=row", "tail[0][0]", always},
		{"tail[0][0]=true", "tail[0][0]", never},
		{"other:=[][]bool{{false}}; other[0][0]=true; _=tail", "grid[1][0]", always},
		{"row:=tail[0]; row=[]bool{false}; row[0]=true", "grid[1][0]", always},
		{"saved:=grid[1][0]; tail[0][0]=true", "saved", always},
	} {
		body := setup + c.write + "; if !" + c.read + " {return}"
		if got := returned(testOf(t, "go", body, "")); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestRangeContents(t *testing.T) {
	const source = "package shop\ntype Item struct{ Price int }\n" +
		"func Reprice(x []Item) {for i:=range x {x[i].Price=5}}\n" +
		"func Batch(x ...Item) {for i:=range x {x[i].Price=5}}\n" +
		"func Inspect(x []Item) {for i:=range x {_=x[i].Price}}"
	const start = "package shop\nimport \"testing\"\nfunc TestShop(t *testing.T){data:=[]Item{{Price:1},{Price:2}};tail:=data[1:];_=tail;"
	for _, c := range []struct{ action, read, want string }{
		{"Reprice(data)", "data[1].Price", maybe},
		{"Reprice(data[1:])", "data[1].Price", maybe},
		{"_=tail[0].Price;Reprice(tail)", "data[1].Price", maybe},
		{"Batch(tail...)", "data[1].Price", maybe},
		{"tail[0].Price=2;Reprice(data)", "tail[0].Price", maybe},
		{"Reprice(tail);tail[0].Price=2", "tail[0].Price", always},
		{"saved:=data[1];Reprice(tail)", "saved.Price", always},
		{"tail=[]Item{{Price:2}};Reprice(tail)", "data[1].Price", always},
		{"Inspect(tail)", "data[1].Price", always},
	} {
		body := start + c.action + ";if " + c.read + "==2 {return}; t.Fatal()}"
		g := lowerFiles(t, map[string]string{"shop.go": source, "shop_test.go": body}, "shop_test.go")
		if got := returned(g); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestRangeNestedIndices(t *testing.T) {
	const rest = "type Item struct{ Tags []Tag }\ntype Tag struct{ Code int }"
	const setup = "data:=[]Item{{},{Tags:[]Tag{{Code:2}}}}; tail:=data[1:]; "
	for _, c := range []struct{ action, want string }{
		{"tail[0].Tags[0].Code=5", maybe},
		{"tail[0].Tags[0]=Tag{Code:5}", maybe},
		{"_=tail[0].Tags[0].Code", always},
		{"tail=[]Item{{Tags:[]Tag{{Code:2}}}};tail[0].Tags[0].Code=5", always},
	} {
		body := setup + c.action + "; if data[1].Tags[0].Code==2 {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestRangeElementReference(t *testing.T) {
	const source = "package shop\ntype Item struct{ Price int }\nfunc Reprice(x []*Item) {for i:=range x {x[i].Price=5}}"
	const start = "package shop\nimport \"testing\"\nfunc TestShop(t *testing.T){p:=&Item{Price:2}; data:=[]*Item{{Price:1},p}; other:=[]*Item{{Price:2}};_,_=data,other;"
	for _, c := range []struct{ arg, want string }{
		{"data", maybe}, {"data[1:]", maybe}, {"other[0:]", always},
	} {
		body := start + "Reprice(" + c.arg + "); if p.Price==2 {return}; t.Fatal()}"
		g := lowerFiles(t, map[string]string{"shop.go": source, "shop_test.go": body}, "shop_test.go")
		if got := returned(g); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestUnresolvedRangeWrite(t *testing.T) {
	const source = "package shop\ntype Item struct{ Price int }\nfunc Total() int {return 3}\nfunc Reprice(x []*Item){for i:=range x{x[i].Price=5}}"
	const start = "package shop\nimport \"testing\"\nfunc TestShop(t *testing.T){\np:=&Item{Price:2};q:=&Item{Price:2};data:=[]*Item{{Price:1},p};tail:=data[1:];_,_=tail,q\n"
	const check = "if got:=Total(); got!=3 {t.Error(got)}\n"
	for _, c := range []struct {
		store  string
		mutate string
		open   bool
	}{
		{"", "tail[0].Price=5", false},
		{"", "it:=tail[0]; it.Price=5", false},
		{"tail[0]=q", "", false},
		{"tail[0]=q", "Reprice(data)", true},
		{"tail[0]=q", "data[:][1].Price=5", true},
		{"", "_=tail[0].Price", false},
		{"", "data[1].Price=5", false},
		{"", "Reprice(tail)", false},
		{"", "Reprice(data)", false},
		{"if false {tail[0]=q}", "Reprice(tail)", false},
		{"tail=[]*Item{q}", "tail[0].Price=5", false},
	} {
		body := start + check + c.store + "\n" + check + c.mutate + "\n" + check + "}"
		g := lowerFiles(t, map[string]string{"shop.go": source, "shop_test.go": body}, "shop_test.go")
		if len(g.Checks) != 3 {
			t.Fatalf("%s / %s: got %d checks", c.store, c.mutate, len(g.Checks))
		}
		first, firstKnown := g.OnModeledPath(g.Checks[0])
		mid, midKnown := g.OnModeledPath(g.Checks[1])
		last, settled := g.OnModeledPath(g.Checks[2])
		if !first || !firstKnown || !mid || !midKnown || settled == c.open || last == c.open {
			t.Errorf("%s / %s: first %v/%v, mid %v/%v, last %v/%v", c.store, c.mutate, first, firstKnown, mid, midKnown, last, settled)
		}
		// Line 6 is c.store, line 7 is mid check, line 8 is c.mutate.
		if c.open && (len(g.Unknowns) == 0 || g.Unknowns[0].Site.Line != 8) {
			t.Errorf("%s / %s: want write site on line 8, got %v", c.store, c.mutate, g.Unknowns)
		}
	}
}

func TestIndexedAddress(t *testing.T) {
	const setup = "data:=[]bool{false,false}; "
	for _, c := range []struct{ action, read, want string }{
		{"p:=&data[1]; *p=true", "data[1]", maybe},
		{"tail:=data[1:]; p:=&tail[0]; *p=true", "data[1]", maybe},
		{"p:=&data[1]; alias:=p; *alias=true", "data[1]", maybe},
		{"p:=&data[1]; alias:=&*p; *alias=true", "data[1]", maybe},
		{"p:=&data[1]; alias:=&*p; data[1]=true", "*alias", maybe},
		{"p:=&data[1]; saved:=*p; alias:=&saved; *alias=true", "data[1]", always},
		{"p:=&data[1]; data[0]=true; *p=true", "data[1]", maybe},
		{"p:=&data[1]; data[1]=true", "*p", maybe},
		{"p:=&data[1]; *p=true", "*p", never},
		{"p:=&data[1]; data=[]bool{false,false}; *p=true", "data[1]", always},
		{"p:=&data[1]; _=p", "data[1]", always},
		{"saved:=data[1]; p:=&saved; *p=true", "data[1]", always},
		{"p:=&data[1]; *p=true; data[1]=false", "data[1]", always},
		{"fill(&data[1])", "data[1]", maybe},
		{"other:=[]bool{false}; fill(&other[0])", "data[1]", always},
	} {
		body := setup + c.action + "; if !" + c.read + " {return}"
		g := testOf(t, "go", body, "func fill(*bool)")
		if len(g.Paths) == 0 {
			t.Fatalf("%s: empty paths", body)
		}
		if got := returned(g); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
	// Nil pointer &*p must not assume non-nil dereference succeeds.
	g := testOf(t, "go", "var p *bool = nil; alias:=&*p; _=alias; if p==nil {return}", "")
	if got := returned(g); got != always {
		t.Errorf("nil pointer &*p changed nil knowledge: %s, want %s", got, always)
	}
}

func TestIndexedFieldAddress(t *testing.T) {
	const setup = "data:=[]Item{{Flag:false},{Flag:false}}; "
	const rest = "type Item struct{ Flag bool }\nfunc fill(*bool)"
	for _, c := range []struct{ action, want string }{
		{"p:=&data[1].Flag; *p=true", maybe},
		{"tail:=data[1:]; p:=&tail[0].Flag; *p=true", maybe},
		{"fill(&data[1].Flag)", maybe},
		{"_= &data[1].Flag", always},
		{"other:=[]Item{{Flag:false}}; fill(&other[0].Flag)", always},
	} {
		body := setup + c.action + "; if !data[1].Flag {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestAddressAcrossStoredPointer(t *testing.T) {
	const rest = "type Item struct{ Flag bool }\ntype Row struct{ Ptr *Item }\nfunc fill(*bool)"
	const setup = "item:=&Item{Flag:false}; other:=&Item{Flag:false}; items:=[]*Item{item}; rows:=[]Row{{Ptr:item}}; _,_,_=other,items,rows; "
	for _, c := range []struct{ action, want string }{
		{"p:=&items[0].Flag; *p=true", maybe},
		{"fill(&rows[0].Ptr.Flag)", maybe},
		{"p:=&items[0].Flag; items[0]=other; *p=true", maybe},
		{"items[0]=other; fill(&items[0].Flag)", always},
		{"copies:=[]Item{*item}; fill(&copies[0].Flag)", always},
		{"copies:=[]Item{*item}; fill(&copies[:][0].Flag)", always},
		{"copies:=[]Item{*item}; p:=&copies[:][0].Flag; *p=true", always},
	} {
		body := setup + c.action + "; if !item.Flag {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
}

func TestAddressThroughViewSelection(t *testing.T) {
	const rest = "type Item struct{ Flag bool }\nfunc fill(*bool)"
	const setup = "item:=&Item{Flag:false}; other:=&Item{Flag:false}; items:=[]*Item{item}; tail:=items[:]; _=other; "
	for _, c := range []struct{ action, read, want string }{
		{"p:=&tail[0].Flag; *p=true", "item.Flag", maybe},
		{"fill(&tail[0].Flag)", "item.Flag", maybe},
		{"p:=&tail[0].Flag; items=[]*Item{other}; *p=true", "item.Flag", maybe},
		{"p:=&tail[0].Flag; items=[]*Item{other}; *p=true", "other.Flag", always},
		{"p:=&tail[0].Flag; _=p", "item.Flag", always},
		{"p:=&tail[0]; *p=other", "item.Flag", always},
		{"tail=[]*Item{other}; p:=&tail[0].Flag; *p=true", "item.Flag", always},
	} {
		body := setup + c.action + "; if !" + c.read + " {return}"
		if got := returned(testOf(t, "go", body, rest)); got != c.want {
			t.Errorf("%s: %s, want %s", body, got, c.want)
		}
	}
	for _, c := range []struct {
		action, changed string
		wantUnknown     bool
	}{
		{"p:=&tail[0].Flag; items[0]=other; *p=true", "item", false},
		{"items[0]=other; p:=&tail[0].Flag; *p=true", "other", true},
		{"p:=&tail[0].Flag; items[0]=other; fill(p)", "item", false},
		{"items[0]=other; fill(&tail[0].Flag)", "other", true},
	} {
		body := setup + c.action + "; if !" + c.changed + ".Flag {return}; if value()!=3 {t.Error()}"
		g := testOf(t, "go", body, rest+"\nfunc value() int {return 3}")
		if len(g.Paths) == 0 {
			t.Fatalf("%s: empty paths", body)
		}
		if len(g.Checks) != 1 || g.IsIdle(g.Checks[0]) {
			t.Errorf("%s: a live check was lost after element replacement", body)
		}
		if c.wantUnknown {
			hasLocated := false
			for _, u := range g.Unknowns {
				if u.Extent == graph.VariableExtent && u.Site.Line > 0 {
					hasLocated = true
					break
				}
			}
			if !hasLocated {
				t.Errorf("%s: expected located VariableExtent unknown, got %+v", body, g.Unknowns)
			}
		}
	}
	// Control: definite early return still marks subsequent check idle.
	idleCtrl := testOf(t, "go", setup+"if !item.Flag {return}; if value()!=3 {t.Error()}", rest+"\nfunc value() int {return 3}")
	if len(idleCtrl.Checks) != 1 || !idleCtrl.IsIdle(idleCtrl.Checks[0]) {
		t.Errorf("expected definite early return to mark check idle")
	}
}
