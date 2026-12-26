package resolve

import "testing"

func TestRustTextReceivers(t *testing.T) {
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
}`,
	})
	for _, c := range []struct{ mark, name, want string }{
		{"//1", "text", "external std::primitive::str"},
		{"//2", "raw", "external std::primitive::str"},
		{"//3", "bytes", "unknown"},
		{"//4", "cstr", "unknown"},
		{"//5", "owned", "external std::string::String"},
	} {
		if got := said(p.Type(at(t, p, "lib.rs", c.mark, c.name))); got != c.want {
			t.Errorf("type of %s = %s, want %s", c.name, got, c.want)
		}
	}
}
