package resolve

import "testing"

func TestRepeatedPatternBindings(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"lib.rs": `fn read(item: Option<Option<u8>>) {
    let Some(item) = item else { return }; //1
    let Some(item) = item else { //2
        drop(item); //3
        return
    };
    drop(item); //4
}`})
	id := func(mark string) Identity { return p.Identity(at(t, p, "lib.rs", mark, "item")) }
	for mark, line := range map[string]int{"//1": 1, "//2": 2, "//3": 2, "//4": 3} {
		if got := id(mark); got.Outcome != Definite || got.Decl.Span().Line != line {
			t.Errorf("%s resolved to %s, want line %d", mark, said(got), line)
		}
	}
	if id("//2").Binding == id("//4").Binding {
		t.Error("shadowing must allocate a different binding")
	}
}

func TestRepeatedPatternConstant(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"lib.rs": `const MARK: u8 = 3;
fn read(a: Option<u8>, b: Option<u8>) {
    let Some(MARK) = a else { return };
    let Some(MARK) = b else { return };
    drop(MARK); //1
}`})
	got := p.Identity(at(t, p, "lib.rs", "//1", "MARK"))
	if got.Outcome != Definite || got.Decl.Span().Line != 1 {
		t.Errorf("constant hidden by a pattern: %s", said(got))
	}
}
