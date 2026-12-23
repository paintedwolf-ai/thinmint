package syntax

import (
	"go/scanner"
	"go/token"
	"slices"
)

// goNewValue reads new(value), where the grammar accepts only a type. The file
// is parsed again with another name for each such new, which makes it a common
// call. Names are read from the source as it is.
func goNewValue(c *converter, it item, _ groups, rest *rule) []*Draft {
	if c.top != nil {
		c.top = nil // only once
		if source := goCommonCalls(it.node, c.source); source != nil {
			if again, err := c.parse(source); err == nil {
				for _, k := range it.kids {
					k.node.read = true
				}
				c.root = again.node
				return c.convert(again)
			}
		}
		if it.node.IsError() {
			return c.convert(it)
		}
	}
	cases := c.kinds[c.grammar.root].Cases[1:]
	r := cases[slices.IndexFunc(cases, func(x *rule) bool { return c.holds(it, x.When) })]
	if r.Escape != "" {
		return escapeNamed(r.Escape)(c, it, r.Given, rest)
	}
	return c.plain(it, r)
}

// goCommonCalls returns source with a common name instead of new before each
// argument that is no type, or nil if there is none.
func goCommonCalls(root *node, source []byte) []byte {
	if !root.HasError() {
		return nil
	}
	var out []byte
	toks := goScan(source)
	for i := range len(toks) - 1 {
		name, open := toks[i], toks[i+1]
		if name.text != "new" || open.kind != token.LPAREN || open.match <= i+2 {
			continue
		}
		if at := toks.typeEnd(i+2, 0); at == open.match || at > 0 && toks[at].kind == token.COMMA {
			continue
		}
		if out == nil {
			out = slices.Clone(source)
		}
		copy(out[name.start:], "neW")
	}
	return out
}

type goToken struct {
	kind  token.Token
	text  string // of a name
	start int
	match int // the bracket that closes this one, or 0
}

type goTokens []goToken

// goScan ends with an EOF.
func goScan(source []byte) goTokens {
	var s scanner.Scanner
	file := token.NewFileSet().AddFile("", -1, len(source))
	s.Init(file, source, nil, 0)
	closes := map[token.Token]token.Token{token.RPAREN: token.LPAREN, token.RBRACK: token.LBRACK, token.RBRACE: token.LBRACE}
	var out goTokens
	var open []int
	for {
		pos, kind, text := s.Scan()
		switch kind {
		case token.LPAREN, token.LBRACK, token.LBRACE:
			open = append(open, len(out))
		case token.RPAREN, token.RBRACK, token.RBRACE:
			// A bracket that does not fit closes nothing.
			if n := len(open); n > 0 && out[open[n-1]].kind == closes[kind] {
				out[open[n-1]].match = len(out)
				open = open[:n-1]
			}
		}
		out = append(out, goToken{kind: kind, text: text, start: file.Offset(pos)})
		if kind == token.EOF {
			return out
		}
	}
}

// typeEnd returns the token after what has the form of a type at i, or 0. It
// says nothing of a type nested below the limit, which then ends where it should.
func (t goTokens) typeEnd(i, depth int) int {
	after := func(i int, kind token.Token) int { // the bracket pair at i
		if t[i].kind != kind || t[i].match == 0 {
			return 0
		}
		return t[i].match + 1
	}
	for {
		next := 0
		switch t[i].kind {
		case token.IDENT:
			return t.nameEnd(i, depth)
		case token.STRUCT, token.INTERFACE:
			return after(i+1, token.LBRACE)
		case token.LPAREN:
			if next = after(i, token.LPAREN); next == 0 || depth < maxDepth && t.typeEnd(i+1, depth+1) != t[i].match {
				return 0
			}
			return next
		case token.MUL, token.CHAN:
			next = i + 1
			if t[i].kind == token.CHAN && t[next].kind == token.ARROW {
				next++
			}
		case token.ARROW:
			if t[i+1].kind == token.CHAN {
				next = i + 2
			}
		case token.LBRACK:
			next = after(i, token.LBRACK)
		case token.MAP:
			next = after(i+1, token.LBRACK)
		case token.FUNC:
			next = after(i+1, token.LPAREN)
			if next > 0 && slices.Contains([]token.Token{token.COMMA, token.RPAREN, token.RBRACK}, t[next].kind) {
				return next // no result
			}
			if next > 0 && t[next].kind == token.LPAREN {
				return after(next, token.LPAREN)
			}
		}
		if next == 0 {
			return 0
		}
		i = next
	}
}

// nameEnd reads a.B[C, D], whose brackets must hold types.
func (t goTokens) nameEnd(i, depth int) int {
	if i++; t[i].kind == token.PERIOD && t[i+1].kind == token.IDENT {
		i += 2
	}
	if t[i].kind != token.LBRACK {
		return i
	}
	end := t[i].match
	if end == 0 {
		return 0
	}
	for at := i; at < end && depth < maxDepth; {
		at = t.typeEnd(at+1, depth+1)
		if at == 0 || at != end && (t[at].kind != token.COMMA) {
			return 0
		}
	}
	return end + 1
}
