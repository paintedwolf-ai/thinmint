package resolve

import "testing"

func TestLiteralReceiverTypes(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"lib.rs": `fn compare(owned: String) {
    let text = "a";
    let raw = r#"a"#;
    let bytes = b"a";
    let cstr = cr#"a"#;
    text.starts_with(""); //1
    raw.ends_with(""); //2
    bytes.starts_with(b""); //3
    cstr.to_bytes(); //4
    owned.contains(""); //5
    let count = 4u32;
    count.count_ones(); //6
    let amount = 4;
    amount; //7
}`,
		"Value.kt": `fun f() {
    val size = 8L
    size.toString() //1
}`,
		"Value.cs": `class Value {
    void F() {
        var units = 8u;
        units.ToString(); //1
    }
}`,
	})
	for _, c := range []struct{ file, mark, name, want string }{
		{"lib.rs", "//1", "text", "external std::primitive::str"},
		{"lib.rs", "//2", "raw", "external std::primitive::str"},
		{"lib.rs", "//3", "bytes", "unknown"},
		{"lib.rs", "//4", "cstr", "unknown"},
		{"lib.rs", "//5", "owned", "external std::string::String"},
		{"lib.rs", "//6", "count", "external std::primitive::u32"},
		{"lib.rs", "//7", "amount", "unknown"},
		{"Value.kt", "//1", "size", "external kotlin.Long"},
		{"Value.cs", "//1", "units", "external System.UInt32"},
	} {
		if got := said(p.Type(at(t, p, c.file, c.mark, c.name))); got != c.want {
			t.Errorf("type of %s = %s, want %s", c.name, got, c.want)
		}
	}
}
