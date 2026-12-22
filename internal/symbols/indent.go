package symbols

import (
	"regexp"
	"slices"
	"strings"
)

// Python y Ruby no tienen llaves: el ámbito lo da la sangría. La pila guarda las clases, módulos y funciones abiertos con la
// sangría de la línea que los abrió; una línea con sangría igual o menor los cierra.

type indentScope struct {
	indent int
	kind   string // class | module | def
	name   string
}

func leadIndent(s string) int {
	n := 0
	for _, c := range s {
		switch c {
		case ' ':
			n++
		case '\t':
			n += 8
		default:
			return n
		}
	}
	return n
}

func indentNames(st []indentScope) string {
	var p []string
	for i := len(st) - 1; i >= 0 && len(p) < maxScopeNames; i-- {
		if st[i].kind != "def" && st[i].name != "" {
			p = append(p, clipName(st[i].name))
		}
	}
	slices.Reverse(p)
	return strings.Join(p, ".")
}

// parenDelta cuenta cuántos paréntesis, corchetes y llaves abre una línea más de los que cierra.
func parenDelta(m string) int {
	d := 0
	for i := 0; i < len(m); i++ {
		switch m[i] {
		case '(', '[', '{':
			d++
		case ')', ']', '}':
			d--
		}
	}
	return d
}

var (
	rePyDef    = regexp.MustCompile(`^\s*(?:async\s+)?def\s+([A-Za-z_]\w*)`)
	rePyClass  = regexp.MustCompile(`^\s*class\s+([A-Za-z_]\w*)`)
	rePyAssign = regexp.MustCompile(`^([A-Za-z_]\w*)\s*(?::\s*[^=]+?)?\s*=\s*[^=]`)
)

func extractPython(text string) []Symbol {
	orig := strings.Split(text, "\n")
	ml := strings.Split(mask(text, maskPython), "\n")
	var out []Symbol
	var st []indentScope
	paren := 0
	for i, m := range ml {
		o := orig[i]
		inParens := paren > 0
		paren += parenDelta(m)
		if paren < 0 {
			paren = 0
		}
		if inParens || strings.TrimSpace(m) == "" {
			continue
		}
		ind := leadIndent(m)
		for len(st) > 0 && st[len(st)-1].indent >= ind {
			st = st[:len(st)-1]
		}
		top := ""
		if len(st) > 0 {
			top = st[len(st)-1].kind
		}
		if sub := rePyDef.FindStringSubmatchIndex(m); sub != nil {
			if top == "" || top == "class" {
				kind := KindFunc
				if top == "class" {
					kind = KindMethod
				}
				out = append(out, Symbol{Name: m[sub[2]:sub[3]], Kind: kind, Line: i + 1, Col: runeCol(o, sub[2]), Scope: indentNames(st), Sig: shortSig(o)})
			}
			st = append(st, indentScope{indent: ind, kind: "def"})
			continue
		}
		if sub := rePyClass.FindStringSubmatchIndex(m); sub != nil {
			if top == "" || top == "class" {
				name := m[sub[2]:sub[3]]
				out = append(out, Symbol{Name: name, Kind: KindClass, Line: i + 1, Col: runeCol(o, sub[2]), Scope: indentNames(st), Sig: shortSig(o)})
				st = append(st, indentScope{indent: ind, kind: "class", name: name})
			} else {
				st = append(st, indentScope{indent: ind, kind: "def"})
			}
			continue
		}
		if top == "" {
			if sub := rePyAssign.FindStringSubmatchIndex(m); sub != nil {
				name := m[sub[2]:sub[3]]
				if strings.HasPrefix(name, "__") {
					continue
				}
				kind := KindVar
				if isMacroName(name) {
					kind = KindConst
				}
				out = append(out, Symbol{Name: name, Kind: kind, Line: i + 1, Col: 1, Sig: shortSig(o)})
			}
		}
	}
	return out
}

var (
	reRbClass  = regexp.MustCompile(`^\s*class\s+(?:<<\s*(self)|([A-Z][\w:]*))`)
	reRbModule = regexp.MustCompile(`^\s*module\s+([A-Z][\w:]*)`)
	reRbDef    = regexp.MustCompile(`^\s*(?:(?:private|public|protected|module_function|private_class_method)\s+)?def\s+(?:(?:self|[A-Z]\w*)\.)?([A-Za-z_]\w*[?!=]?)`)
	reRbConst  = regexp.MustCompile(`^\s*([A-Z][A-Z0-9_]*)\s*=[^=~>]`)
)

func extractRuby(text string) []Symbol {
	orig := strings.Split(text, "\n")
	ml := strings.Split(mask(text, maskRuby), "\n")
	var out []Symbol
	var st []indentScope
	inBegin := false
	for i, m := range ml {
		o := orig[i]
		if strings.HasPrefix(o, "=begin") {
			inBegin = true
		}
		if inBegin {
			if strings.HasPrefix(o, "=end") {
				inBegin = false
			}
			continue
		}
		if strings.TrimSpace(m) == "" {
			continue
		}
		ind := leadIndent(m)
		for len(st) > 0 && st[len(st)-1].indent >= ind {
			st = st[:len(st)-1]
		}
		top := ""
		if len(st) > 0 {
			top = st[len(st)-1].kind
		}
		if sub := reRbClass.FindStringSubmatchIndex(m); sub != nil {
			if sub[2] >= 0 { // class << self
				st = append(st, indentScope{indent: ind, kind: "class"})
				continue
			}
			name := m[sub[4]:sub[5]]
			out = append(out, Symbol{Name: name, Kind: KindClass, Line: i + 1, Col: runeCol(o, sub[4]), Scope: indentNames(st), Sig: shortSig(o)})
			st = append(st, indentScope{indent: ind, kind: "class", name: name})
			continue
		}
		if sub := reRbModule.FindStringSubmatchIndex(m); sub != nil {
			name := m[sub[2]:sub[3]]
			out = append(out, Symbol{Name: name, Kind: KindModule, Line: i + 1, Col: runeCol(o, sub[2]), Scope: indentNames(st), Sig: shortSig(o)})
			st = append(st, indentScope{indent: ind, kind: "module", name: name})
			continue
		}
		if sub := reRbDef.FindStringSubmatchIndex(m); sub != nil {
			if top != "def" {
				kind := KindFunc
				if top != "" {
					kind = KindMethod
				}
				out = append(out, Symbol{Name: m[sub[2]:sub[3]], Kind: kind, Line: i + 1, Col: runeCol(o, sub[2]), Scope: indentNames(st), Sig: shortSig(o)})
			}
			st = append(st, indentScope{indent: ind, kind: "def"})
			continue
		}
		if top != "def" {
			if sub := reRbConst.FindStringSubmatchIndex(m); sub != nil {
				out = append(out, Symbol{Name: m[sub[2]:sub[3]], Kind: KindConst, Line: i + 1, Col: runeCol(o, sub[2]), Scope: indentNames(st), Sig: shortSig(o)})
			}
		}
	}
	return out
}
