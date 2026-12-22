package md

import (
	"net/url"
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

// Local la implementa el Linker que sabe en qué proyecto se está escribiendo: con eso, una URL pegada de este mismo
// proyecto se acorta a `@12` y la de otro proyecto de la organización a `otro@12`.
type Local interface {
	Local() (org, project string)
}

// originOf reduce una URL base a «esquema://host», en minúsculas; vacío si no es una URL http(s).
func originOf(base string) string {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return strings.ToLower(u.Scheme + "://" + u.Host)
}

func slugOK(s string) bool {
	if s == "" || len(s) > 64 || !isAlnum(s[0]) || !isAlnum(s[len(s)-1]) {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !isSlugChar(s[i]) {
			return false
		}
	}
	return true
}

// ownRef reconoce una URL de este jighub que apunta a un cambio, issue o propuesta
// (`https://…/equipo/proj/cambio/12`, `…/issues/7`, `…/propuestas/3`) y devuelve cómo se escribiría y a dónde va.
func ownRef(raw string, l Linker) (label, href string, kind TokenKind, ok bool) {
	o := origin.Load()
	if o == nil {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.RawQuery != "" || u.Fragment != "" || u.User != nil || strings.ToLower(u.Scheme+"://"+u.Host) != *o {
		return
	}
	parts := strings.Split(strings.Trim(u.EscapedPath(), "/"), "/")
	if len(parts) != 4 || !slugOK(parts[0]) || !slugOK(parts[1]) {
		return
	}
	switch parts[2] {
	case "cambio":
		kind = TokLand
	case "issues", "propuestas":
		kind = TokItem
	default:
		return
	}
	if len(parts[3]) > 12 || parseUint(parts[3]) == 0 || strings.TrimLeft(parts[3], "0123456789") != "" {
		return
	}
	mark := "@"
	if kind == TokItem {
		mark = "#"
	}
	org, proj := parts[0], parts[1]
	label = org + "/" + proj + mark + parts[3]
	if loc, isLocal := l.(Local); isLocal {
		lo, lp := loc.Local()
		switch {
		case lo == org && lp == proj:
			label = mark + parts[3]
		case lo == org:
			label = proj + mark + parts[3]
		}
	}
	return label, "/" + org + "/" + proj + "/" + parts[2] + "/" + parts[3], kind, true
}

type urlTransformer struct{}

func (urlTransformer) Transform(doc *ast.Document, reader text.Reader, pc parser.Context) {
	if origin.Load() == nil {
		return
	}
	src := reader.Source()
	linker, _ := pc.Get(keyLinker).(Linker)
	var autos []*ast.AutoLink
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if a, ok := n.(*ast.AutoLink); ok && entering && a.AutoLinkType == ast.AutoLinkURL {
			autos = append(autos, a)
		}
		return ast.WalkContinue, nil
	})
	for _, a := range autos {
		label, href, kind, ok := ownRef(string(a.URL(src)), linker)
		if !ok {
			continue
		}
		rn := &refNode{tok: Token{Kind: kind, Raw: label}, href: href}
		a.Parent().ReplaceChild(a.Parent(), a, rn)
	}
}
