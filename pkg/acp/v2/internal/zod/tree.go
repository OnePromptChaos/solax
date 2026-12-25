package zod

import (
	"bytes"
	"encoding/json/jsontext"
	"strconv"
	"strings"
)

type node struct {
	kind     byte
	raw      []byte
	members  []member
	elements []*node
	index    map[string]int
}

type member struct {
	name  string
	value *node
}

const indexFrom = 16

func kindOf(n *node) byte {
	if n == nil {
		return 0
	}
	return n.kind
}

func (n *node) get(name string) *node {
	if n.index != nil {
		if i, ok := n.index[name]; ok {
			return n.members[i].value
		}
		return nil
	}
	for _, m := range n.members {
		if m.name == name {
			return m.value
		}
	}
	return nil
}

func (n *node) text() string { return Unquote(n.raw) }

func Unquote(raw []byte) string {
	body := raw[1 : len(raw)-1]
	if bytes.IndexByte(body, '\\') < 0 {
		return string(body)
	}
	text, _ := jsontext.AppendUnquote(nil, raw)
	return string(text)
}

func (n *node) number() (float64, bool) {
	f, err := strconv.ParseFloat(string(n.raw), 64)
	return f, err == nil
}

func newObject(members []member) *node {
	n := &node{kind: '{', members: members}
	n.indexMembers()
	return n
}

func (n *node) indexMembers() {
	if len(n.members) > indexFrom {
		n.index = make(map[string]int, len(n.members))
		for i, m := range n.members {
			n.index[m.name] = i
		}
	}
}

type parser struct {
	data  []byte
	text  string
	block []node
	grown int
}

func parseTree(data []byte) *node {
	p := parser{data: data}
	n, _ := p.value(p.space(0))
	return n
}

func (p *parser) node(kind byte) *node {
	if len(p.block) == 0 {
		p.grown = min(max(p.grown*2, 4), 64)
		p.block = make([]node, p.grown)
	}
	n := &p.block[0]
	p.block = p.block[1:]
	n.kind = kind
	return n
}

func (p *parser) space(i int) int {
	for i < len(p.data) {
		switch p.data[i] {
		case ' ', '\t', '\n', '\r':
			i++
		default:
			return i
		}
	}
	return i
}

func (p *parser) value(i int) (*node, int) {
	start, c := i, p.data[i]
	switch c {
	case '{':
		n := p.node('{')
		i = p.space(i + 1)
		for p.data[i] != '}' {
			end := p.stringEnd(i)
			name := p.name(i, end)
			var value *node
			value, i = p.value(p.space(p.space(end) + 1))
			n.members = append(n.members, member{name, value})
			if i = p.space(i); p.data[i] == ',' {
				i = p.space(i + 1)
			}
		}
		i++
		n.indexMembers()
		n.raw = p.data[start:i]
		return n, i
	case '[':
		n := p.node('[')
		i = p.space(i + 1)
		for p.data[i] != ']' {
			var element *node
			element, i = p.value(i)
			n.elements = append(n.elements, element)
			if i = p.space(i); p.data[i] == ',' {
				i = p.space(i + 1)
			}
		}
		i++
		n.raw = p.data[start:i]
		return n, i
	case '"':
		i = p.stringEnd(i)
	case 't', 'n':
		i += 4
	case 'f':
		i += 5
	default:
		c = '0'
		for i < len(p.data) && strings.IndexByte("+-0123456789.eE", p.data[i]) >= 0 {
			i++
		}
	}
	n := p.node(c)
	n.raw = p.data[start:i]
	return n, i
}

func (p *parser) name(start, end int) string {
	if bytes.IndexByte(p.data[start+1:end-1], '\\') >= 0 {
		return Unquote(p.data[start:end])
	}
	if p.text == "" {
		p.text = string(p.data)
	}
	return p.text[start+1 : end-1]
}

func (p *parser) stringEnd(i int) int {
	for i++; p.data[i] != '"'; i++ {
		if p.data[i] == '\\' {
			i++
		}
	}
	return i + 1
}

func encode(dst []byte, n *node) []byte {
	if n.raw != nil {
		return append(dst, n.raw...)
	}
	switch n.kind {
	case '{':
		dst = append(dst, '{')
		for i, m := range n.members {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst, _ = jsontext.AppendQuote(dst, m.name)
			dst = append(dst, ':')
			dst = encode(dst, m.value)
		}
		return append(dst, '}')
	case '[':
		dst = append(dst, '[')
		for i, e := range n.elements {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = encode(dst, e)
		}
		return append(dst, ']')
	}
	return dst
}
