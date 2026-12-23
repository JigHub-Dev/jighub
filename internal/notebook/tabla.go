package notebook

// La tabla de una salida HTML (un DataFrame de pandas): del HTML solo se toman las filas, las celdas y su texto. Ninguna
// etiqueta ni atributo pasa a la página, que escribe la suya.

import (
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	maxTableSource = 256 << 10
	maxTableRows   = 200
	maxTableCols   = 50
	maxTableCell   = 500 // runas por celda
	maxTableNodes  = 20000
)

// Table es la tabla de una salida.
type Table struct {
	Rows [][]TableCell
	Cut  bool // no salió entera
}

// TableCell es una celda ya reducida a texto.
type TableCell struct {
	Text             string
	Head             bool
	Colspan, Rowspan int // 1 salvo que la celda ocupe más
}

// Plain es la tabla como texto separado por tabuladores, para quien no la dibuja.
func (t *Table) Plain() string {
	var b strings.Builder
	for _, row := range t.Rows {
		for i, c := range row {
			if i > 0 {
				b.WriteByte('\t')
			}
			b.WriteString(c.Text)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// htmlTable es la única tabla de src; nil si no tiene, tiene varias o una dentro de otra, o pasa de los topes de tamaño.
func htmlTable(src string) *Table {
	if len(src) > maxTableSource || !strings.Contains(src, "<table") {
		return nil
	}
	nodes, err := html.ParseFragment(strings.NewReader(src), &html.Node{Type: html.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return nil
	}
	seen := 0
	var tables []*html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if seen++; seen > maxTableNodes {
			return
		}
		if n.DataAtom == atom.Table {
			tables = append(tables, n)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	for _, n := range nodes {
		find(n)
	}
	if len(tables) != 1 || seen > maxTableNodes {
		return nil
	}
	t := &Table{}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.DataAtom != atom.Tr {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			return
		}
		if len(t.Rows) >= maxTableRows {
			t.Cut = true
			return
		}
		var row []TableCell
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c.DataAtom != atom.Td && c.DataAtom != atom.Th {
				continue
			}
			if len(row) >= maxTableCols {
				t.Cut = true
				break
			}
			cell := TableCell{Head: c.DataAtom == atom.Th, Colspan: span(c, "colspan"), Rowspan: span(c, "rowspan")}
			var b strings.Builder
			cellText(&b, c)
			cell.Text = strings.Join(strings.Fields(b.String()), " ")
			if r := []rune(cell.Text); len(r) > maxTableCell {
				cell.Text, t.Cut = string(r[:maxTableCell])+"…", true
			}
			row = append(row, cell)
		}
		if len(row) > 0 {
			t.Rows = append(t.Rows, row)
		}
	}
	walk(tables[0])
	if len(t.Rows) == 0 {
		return nil
	}
	return t
}

func cellText(b *strings.Builder, n *html.Node) {
	if b.Len() > 4*maxTableCell {
		return
	}
	switch {
	case n.Type == html.TextNode:
		b.WriteString(n.Data)
		return
	case n.DataAtom == atom.Script || n.DataAtom == atom.Style:
		return
	case n.DataAtom == atom.Br:
		b.WriteByte(' ')
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		cellText(b, c)
	}
}

func span(n *html.Node, name string) int {
	for _, a := range n.Attr {
		if a.Key == name {
			if v, err := strconv.Atoi(a.Val); err == nil && v > 1 {
				return min(v, maxTableCols)
			}
		}
	}
	return 1
}
