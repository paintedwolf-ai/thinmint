package frameworks

import (
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/docload"
)

// LifecycleRow is what a name does for the tests around it: it registers one,
// runs around it, or supplies its inputs or rows.
// Of the places listed for one input, the first that is present is used.
type LifecycleRow struct {
	Registers   string   `doc:"registers" oneof:"test suite section hook provider rows factory skip none"`
	By          string   `doc:"by" oneof:"annotation call convention base"`
	FixedMethod bool     `doc:"fixed_method"`
	Title       []Source `doc:"title"` // each one present is a name
	Body        []Source `doc:"body"`
	Within      []Source `doc:"within"` // names the class around the test
	Yields      string   `doc:"yields"` // the chain that continues here
	Runs        string   `doc:"runs" oneof:"all one"`
	Modifies    []string `doc:"modifies" oneof:"skip focus lenient rows tag must_fail"`
	SkipWhen    string   `doc:"skip_when" oneof:"true false unknown"`
	Condition   []Source `doc:"condition"`

	MessageArgument string `doc:"message_argument"`

	Convention *Convention `doc:"convention"`                      // for by: convention
	Modifiers  []string    `doc:"modifiers" oneof:"public static"` // the runner takes only a declaration with all of them

	When     string `doc:"when" oneof:"before after around"`
	Each     string `doc:"each" oneof:"test scope"`
	RunsAt   string `doc:"runs_at" oneof:"yield parameter"`      // where the code around a test runs it
	Order    string `doc:"order" oneof:"written reversed first"` // among the hooks of one scope. first: before the others with the same when and each
	Instance string `doc:"instance" oneof:"test scope"`

	Through  string   `doc:"through" oneof:"field parameter context"`
	Matched  string   `doc:"matched" oneof:"name type position"`
	Asks     []Source `doc:"asks"`     // the names of providers that the test needs without a parameter
	Searched []string `doc:"searched"` // class, file, or a file name to look for in each directory outward
	Shared   bool     `doc:"shared"`
	Provides string   `doc:"provides"` // the provided value, whose members have rows

	Marks      *Marks                 `doc:"marks"`
	Rows       *Rows                  `doc:"rows"`
	Takes      *Takes                 `doc:"takes"`   // for one of several alternatives
	Options    []Option[LifecycleRow] `doc:"options"` // what other arguments change
	Completion *int                   `doc:"completion_parameter"`
	Result     string                 `doc:"result" oneof:"ignored truth failure settles unknown"`
}

// Convention is a documented rule of a runner. Every part it states must hold.
// Without prefix and pattern, the declaration has the name of the row.
type Convention struct {
	Prefix     string   `doc:"prefix"`
	Pattern    string   `doc:"pattern"`
	Kind       string   `doc:"kind" oneof:"function class member field"`
	Files      []string `doc:"files"`
	FileOption string   `doc:"file_option"` // replaces the default file patterns
	Parameter  string   `doc:"parameter"`
	Escape     string   `doc:"escape"`  // what the runner also asks of the declaration, read by a lifecycle escape
	Without    []string `doc:"without"` // members that rule the declaration out

	Configured []string `doc:"configured"` // the options of the runner that replace a part of the convention

	pattern *regexp.Regexp
}

// DecodeDoc reads a convention from a table.
func (c *Convention) DecodeDoc(n *docload.Node) error {
	type fields Convention
	if err := docload.Into(n, (*fields)(c)); err != nil {
		return err
	}
	if c.FileOption != "" && len(c.Files) == 0 {
		return n.Errorf("file_option needs default files")
	}
	if c.Pattern == "" {
		return nil
	}
	if c.Prefix != "" {
		return n.Errorf("a convention has a prefix or a pattern")
	}
	pattern, err := regexp.Compile(c.Pattern)
	if err != nil {
		return n.Errorf("pattern: %v", err)
	}
	c.pattern = pattern
	return nil
}

// Fits reports whether a name is one that the convention means. A convention
// without a prefix or a pattern means the name of its row.
func (c *Convention) Fits(row, name string) bool {
	switch {
	case name == "":
		return false
	case c.pattern != nil:
		return c.pattern.MatchString(name)
	case c.Prefix != "":
		return strings.HasPrefix(name, c.Prefix)
	}
	return name == row
}

// Marks says that the annotation, or a member of it without a row of its own, is a
// mark that the project can read. A member name is enough for that, since a mark
// that is read is only unknown.
type Marks struct {
	Given    *MarkSetting `doc:"given"`
	Declared *Declared    `doc:"declared"`
}

// MarkSetting activates a mark for async tests when the effective option matches.
type MarkSetting struct {
	Option   string `doc:"option,required"`
	Value    string `doc:"value,required"`
	Override *struct {
		Arguments string `doc:"arguments,required"`
		Flag      string `doc:"flag,required"`
	} `doc:"override"`
}

// MarkReaders says how the marks of a framework are read, by the code of a project
// and by the options of the runner.
type MarkReaders struct {
	ReadBy     []string `doc:"read_by,required"` // members, with the name of the mark as the first argument
	Objects    []string `doc:"objects,required"` // the types that have these members, or lead to an object that has
	Files      []string `doc:"files"`            // the names of the files that the runner loads as its own code
	Hooks      string   `doc:"hooks"`            // how the names of the functions begin that the runner calls
	Configured []string `doc:"configured"`       // the options that select tests by their marks
}

// Declared says how a project declares a mark as its own: in an option of the
// runner with one mark to a line, or by a call that adds such a line to it.
type Declared struct {
	Option string `doc:"option,required"`
	By     string `doc:"by"` // a member that is called with the option and the line
}

// Rows says where the rows of a test come from and how they reach it.
type Rows struct {
	Source string   `doc:"source,required" oneof:"values product generated"`
	At     []Source `doc:"at"`
	Reach  string   `doc:"reach" oneof:"position arrays names value"`
	Names  []Source `doc:"names"`
	Labels []Source `doc:"labels"` // a sequence read for display only
}

// AppliesBy reports whether the row accepts this use of a name.
// An unspecified use accepts both calls and annotations.
func (r *LifecycleRow) AppliesBy(way string) bool {
	return r.By == "" || (r.By == "annotation") == (way == "annotation")
}

// By keeps the rows that apply to an annotation, or those that apply to a call.
// A row that does not say how it applies is kept.
func (m Match) By(way string) (Match, bool) {
	var out Match
	for i, from := range m.From {
		rows := slices.DeleteFunc(slices.Clone(m.lifecycle[i]), func(r *LifecycleRow) bool {
			return !r.AppliesBy(way)
		})
		if len(rows)+len(m.checks[i]) > 0 {
			out.From, out.checks, out.lifecycle = append(out.From, from), append(out.checks, m.checks[i]), append(out.lifecycle, rows)
		}
	}
	return out, out.From != nil
}

func (r *LifecycleRow) takes() *Takes                   { return r.Takes }
func (r *LifecycleRow) options() []Option[LifecycleRow] { return r.Options }

func (r *LifecycleRow) validate(n *docload.Node) error {
	unasked := r.Registers == "provider" && r.When == "before"
	for _, f := range []fault{
		{r.Registers == "none" && (r.By != "annotation" || len(n.Object) != 2), "registers: none requires only by: annotation"},
		{r.Registers == "" && r.Modifies == nil && r.Through == "" && r.Instance == "" && r.Asks == nil && r.Marks == nil, "a lifecycle row registers, modifies, provides or asks for something"},
		{(r.By == "convention") != (r.Convention != nil), "by: convention needs a convention, and nothing else takes one"},
		{r.FixedMethod && (r.By != "call" || !(r.Registers == "test" || r.Registers == "hook" && r.When == "after" && r.Each != "scope") || !slices.ContainsFunc(r.Body, func(s Source) bool { return s.From == "argument" })), "fixed_method needs a test or cleanup registered by call with a body argument"},
		{r.Registers == "hook" && r.When == "" || r.When != "" && r.Registers != "hook" && !unasked, "a hook needs when, and only a provider that runs unasked has when: before"},
		{r.Completion != nil && (r.Registers != "hook" || r.Result != "settles"), "completion_parameter needs a nonnegative position on a hook with result: settles"},
		{r.Order != "" && r.Registers != "hook", "only a hook has an order"},
		{r.RunsAt != "" && r.When != "around" && r.Registers != "provider", "runs_at belongs to a hook with when: around, or to a provider"},
		{r.Modifiers != nil && r.By != "annotation" && r.By != "convention", "modifiers belong to a declaration, by: annotation or convention"},
		{r.Registers == "rows" && r.Rows == nil, "registers: rows needs rows"},
		{r.Registers == "" && (r.Title != nil || r.Body != nil || r.Within != nil), "title, body and within belong to what is registered"},
		{(r.SkipWhen == "true" || r.SkipWhen == "false") && r.Condition == nil, "skip_when: true and false need a condition"},
		{(r.SkipWhen != "" || r.Condition != nil) && r.Registers != "skip" && r.Modifies == nil, "skip_when and condition belong to a skip, or to what a row modifies"},
		{(r.Matched != "" || r.Provides != "") && r.Through == "", "matched and provides need through"},
		{r.Searched != nil && r.Matched != "name" && r.Asks == nil, "searched needs matched: name, or asks"},
		{(r.Asks != nil || r.Marks != nil) && r.By != "annotation", "asks and marks belong to an annotation"},
		{r.MessageArgument != "" && (r.By != "annotation" || !slices.Contains(r.Modifies, "must_fail")), "message_argument belongs to a must_fail annotation"},
		{r.Shared && r.Registers != "provider", "only a provider is shared"},
	} {
		if f.found {
			return n.Errorf("%s", f.says)
		}
	}
	return nil
}

// Binding says how code reaches the names of a table. One field is set, and
// beside it Callable for a loaded value, Space for non-values, From for the
// runners supplying ambient names, or Equality for language equality matchers.
type Binding struct {
	Import   string   `doc:"import"`
	Callable string   `doc:"callable"`
	Ambient  bool     `doc:"ambient"`
	From     []string `doc:"from"` // the runners that supply the ambient names
	Base     string   `doc:"base"`
	Provided string   `doc:"provided"`
	Chain    string   `doc:"chain"`
	Matcher  string   `doc:"matcher"`
	Equality bool     `doc:"equality"`
	Space    string   `doc:"space" oneof:"macro"`
}

// DecodeDoc reads a binding from a table.
func (b *Binding) DecodeDoc(n *docload.Node) error {
	type fields Binding
	if err := docload.Into(n, (*fields)(b)); err != nil {
		return err
	}
	if n.Object["ambient"] != nil && !b.Ambient {
		return n.Errorf("a binding that is not ambient does not say so")
	}
	if b.Equality && b.Matcher == "" {
		return n.Errorf("equality belongs to a matcher")
	}
	if b.From != nil && !b.Ambient {
		return n.Errorf("from belongs to ambient")
	}
	if b.Callable != "" && (b.Import == "" || b.Space != "") {
		return n.Errorf("callable belongs to a value import")
	}
	ways := n.Keys()
	ways = slices.DeleteFunc(ways, func(key string) bool {
		return key == "callable" || key == "space" || key == "equality" || key == "from"
	})
	if len(ways) != 1 {
		return n.Errorf("a binding is one way to reach the table")
	}
	return nil
}
