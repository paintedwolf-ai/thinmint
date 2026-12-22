package frameworks

import "github.com/paintedwolf-ai/thinmint/internal/docload"

// LifecycleRow is what a name does for the tests around it: it registers one,
// runs around it, or supplies its inputs or rows.
type LifecycleRow struct {
	Registers string   `doc:"registers" oneof:"test suite section hook provider rows factory skip"`
	By        string   `doc:"by" oneof:"annotation call convention base"`
	Title     *Source  `doc:"title"`
	Body      *Source  `doc:"body"`
	Runs      string   `doc:"runs" oneof:"all one"`
	Modifies  []string `doc:"modifies" oneof:"skip focus lenient rows tag must_fail"`
	SkipWhen  string   `doc:"skip_when" oneof:"true false unknown"`
	Condition *Source  `doc:"condition"`

	Convention *Convention `doc:"convention"` // for by: convention

	When     string `doc:"when" oneof:"before after around"`
	Each     string `doc:"each" oneof:"test scope"`
	Instance string `doc:"instance" oneof:"test scope"`

	Through  string   `doc:"through" oneof:"field parameter lazy context"`
	Matched  string   `doc:"matched" oneof:"name type position"`
	Searched []string `doc:"searched"` // class, file, or a file name to look for in each directory outward
	Shared   bool     `doc:"shared"`
	Provides string   `doc:"provides"` // the provided value, whose members have rows

	Rows   *Rows  `doc:"rows"`
	Result string `doc:"result" oneof:"ignored truth failure settles"`
}

// Convention is a documented rule of a runner. Every part it states must hold.
type Convention struct {
	Prefix    string   `doc:"prefix"`
	Pattern   string   `doc:"pattern"`
	Kind      string   `doc:"kind" oneof:"function class member"`
	Files     []string `doc:"files"`
	Parameter string   `doc:"parameter"`
	Base      string   `doc:"base"`
}

// Rows says where the rows of a test come from and how they reach it.
type Rows struct {
	Source    string  `doc:"source,required" oneof:"values product text member loop attached generated"`
	At        *Source `doc:"at"`
	Separator string  `doc:"separator"`
	Reach     string  `doc:"reach" oneof:"position names value"`
	Names     *Source `doc:"names"`
}

func (r *LifecycleRow) validate(n *docload.Node) error {
	switch {
	case r.Registers == "" && r.Modifies == nil && r.Through == "" && r.Instance == "":
		return n.Errorf("a lifecycle row registers, modifies or provides something")
	case (r.By == "convention") != (r.Convention != nil):
		return n.Errorf("by: convention needs a convention, and nothing else takes one")
	case (r.Registers == "hook") != (r.When != ""):
		return n.Errorf("a hook needs when, and nothing else takes it")
	}
	return nil
}

// Binding says how code reaches the names of a table. One field is set.
type Binding struct {
	Import    string `doc:"import"`
	Ambient   bool   `doc:"ambient"`
	Extension string `doc:"extension"`
	Base      string `doc:"base"`
	Provided  string `doc:"provided"`
	Chain     string `doc:"chain"`
	Matcher   string `doc:"matcher"`
}

// DecodeDoc reads a binding from a table.
func (b *Binding) DecodeDoc(n *docload.Node) error {
	type fields Binding
	if err := docload.Into(n, (*fields)(b)); err != nil {
		return err
	}
	if len(n.Object) != 1 {
		return n.Errorf("a binding is one way to reach the table")
	}
	return nil
}
