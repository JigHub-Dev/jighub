package md

// Un párrafo que es solo «[[_TOC_]]» o «[TOC]» (como en GitLab) sale como el índice de los encabezados del documento. Solo el
// primero: repetirlo no multiplica la página.

import (
	"strings"

	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
)

const maxTOCEntries = 200

type tocTransformer struct{}

func (tocTransformer) Transform(doc *ast.Document, reader text.Reader, _ parser.Context) {
	src := reader.Source()
	var mark ast.Node
	var heads []*ast.Heading
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		switch v := n.(type) {
		case *ast.Heading:
			if len(heads) < maxTOCEntries {
				heads = append(heads, v)
			}
		case *ast.Paragraph:
			if mark == nil && isTOCMark(v, src) {
				mark = v
			}
		}
	}
	if mark == nil || len(heads) == 0 {
		return
	}
	type level struct {
		n    int
		list *ast.List
	}
	newList := func() *ast.List {
		l := ast.NewList('-')
		l.IsTight = true
		return l
	}
	root := newList()
	var stack []level
	for _, h := range heads {
		id, ok := h.AttributeString("id")
		raw, isBytes := id.([]byte)
		title := strings.TrimSpace(headingText(h, src))
		if !ok || !isBytes || title == "" {
			continue
		}
		if len(stack) == 0 {
			stack = []level{{h.Level, root}}
		}
		for len(stack) > 1 && h.Level < stack[len(stack)-1].n {
			stack = stack[:len(stack)-1]
		}
		if top := stack[len(stack)-1]; h.Level > top.n && top.list.LastChild() != nil {
			sub := newList()
			top.list.LastChild().AppendChild(top.list.LastChild(), sub)
			stack = append(stack, level{h.Level, sub})
		}
		link := ast.NewLink()
		link.Destination = append([]byte("#"), raw...)
		link.AppendChild(link, ast.NewString([]byte(title)))
		block := ast.NewTextBlock()
		block.AppendChild(block, link)
		item := ast.NewListItem(2)
		item.AppendChild(item, block)
		list := stack[len(stack)-1].list
		list.AppendChild(list, item)
	}
	if root.ChildCount() > 0 {
		doc.ReplaceChild(doc, mark, root)
	}
}

func isTOCMark(p *ast.Paragraph, src []byte) bool {
	if p.Lines().Len() != 1 {
		return false
	}
	line := p.Lines().At(0)
	switch strings.TrimSpace(string(line.Value(src))) {
	case "[[_TOC_]]": // en una wiki llega como enlace a una página: cuenta la línea escrita
		return true
	case "[TOC]":
		_, link := p.FirstChild().(*ast.Link)
		return !link // con su definición es un enlace
	}
	return false
}

// headingText es el texto de un encabezado sin su formato.
func headingText(h ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(h, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Text:
			b.Write(v.Segment.Value(src))
		case *ast.String:
			b.Write(v.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}
