package tsdef

import "strconv"

type Schema struct {
	Validators map[string]*Zod
	Types      []Definition
	Constants  []Constant
}

type Definition struct {
	Name    string
	Comment string
	Type    *Type
}

type Kind uint8

const (
	KindInvalid Kind = iota
	KindRef

	KindString
	KindNumber
	KindBoolean
	KindUnknown
	KindAny
	KindNever
	KindNull

	KindLiteral
	KindUnion
	KindIntersection
	KindArray
	KindObject
)

var kindNames = [...]string{
	KindInvalid: "invalid", KindRef: "ref",
	KindString: "string", KindNumber: "number", KindBoolean: "boolean", KindUnknown: "unknown",
	KindAny: "any", KindNever: "never", KindNull: "null",
	KindLiteral: "literal", KindUnion: "union", KindIntersection: "intersection",
	KindArray: "array", KindObject: "object",
}

func (k Kind) String() string {
	if int(k) < len(kindNames) {
		return kindNames[k]
	}
	return "Kind(" + strconv.Itoa(int(k)) + ")"
}

type Type struct {
	Number  string
	Kind    Kind
	Name    string
	Literal string
	Members []*Type
	Fields  []Field
	Element *Type
}

type Field struct {
	Name     string
	Comment  string
	Optional bool
	Type     *Type
	Tristate bool
}

type Constant struct {
	Name    string
	Value   string
	Members []Constant
}

func (t *Type) Field(name string) *Field {
	for i := range t.Fields {
		if t.Fields[i].Name == name {
			return &t.Fields[i]
		}
	}
	return nil
}

func (t *Type) NonNull() (*Type, bool) {
	if t.Kind != KindUnion {
		return t, t.Kind == KindNull
	}
	var members []*Type
	null := false
	for _, m := range t.Members {
		if m.Kind == KindNull {
			null = true
		} else {
			members = append(members, m)
		}
	}
	if len(members) == 1 {
		return members[0], null
	}
	return &Type{Kind: KindUnion, Members: members}, null
}
