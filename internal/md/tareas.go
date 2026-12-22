package md

import (
	"errors"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/web/static"
)

// ErrNoTask es lo que devuelve ToggleTask cuando el texto ya no tiene esa casilla (alguien lo editó).
var ErrNoTask = errors.New("el texto ya no tiene esa casilla")

// TaskCount cuenta las casillas de un texto.
type TaskCount struct{ Done, Total int }

const attrTaskN = "jighub.tarea"

// walkTasks recorre las casillas del texto en orden de aparición (el mismo que usa el render para numerarlas).
func walkTasks(src []byte, f func(n int, box *east.TaskCheckBox)) error {
	var doc ast.Node
	if read, err := study(src, func() { doc, _ = parseCapped(rich.Parser(), src, newContext) }); !read {
		return err
	}
	n := 0
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if box, ok := node.(*east.TaskCheckBox); ok && entering {
			n++
			f(n, box)
		}
		return ast.WalkContinue, nil
	})
	return nil
}

// tasksHere es Tasks en este proceso (ver aparte.go).
func tasksHere(src []byte) (TaskCount, error) {
	var c TaskCount
	err := walkTasks(src, func(_ int, box *east.TaskCheckBox) {
		c.Total++
		if box.IsChecked {
			c.Done++
		}
	})
	return c, err
}

// toggleTaskHere es ToggleTask en este proceso (ver aparte.go).
func toggleTaskHere(src string, n int) (string, error) {
	pos := -1
	err := walkTasks([]byte(src), func(i int, box *east.TaskCheckBox) {
		if i != n {
			return
		}
		lines := box.Parent().Lines()
		if lines == nil || lines.Len() == 0 {
			return
		}
		pos = lines.At(0).Start
	})
	if err != nil {
		return src, err
	}
	// La casilla ocupa el comienzo de la primera línea del texto del elemento: «[ ]», «[x]» o «[X]».
	if pos < 0 || pos+2 >= len(src) || src[pos] != '[' || src[pos+2] != ']' {
		return src, ErrNoTask
	}
	var c byte
	switch src[pos+1] {
	case ' ', '\t':
		c = 'x'
	case 'x', 'X':
		c = ' '
	default:
		return src, ErrNoTask
	}
	return src[:pos+1] + string(c) + src[pos+2:], nil
}

type taskTransformer struct{}

func (taskTransformer) Transform(doc *ast.Document, _ text.Reader, _ parser.Context) {
	n := 0
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if _, ok := node.(*east.TaskCheckBox); ok && entering {
			n++
			node.SetAttributeString(attrTaskN, n)
		}
		return ast.WalkContinue, nil
	})
}

// renderTask pinta una casilla: de solo lectura, como la de GFM; con formulario, un botón de envío con aspecto de
// casilla (funciona sin JS, y con hx-boost no recarga la página).
func renderTask(w util.BufWriter, source []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	box := node.(*east.TaskCheckBox)
	st := stateOf(node)
	nv, _ := node.AttributeString(attrTaskN)
	num, _ := nv.(int)
	if st == nil || st.Tasks == nil || num == 0 {
		if box.IsChecked {
			_, _ = w.WriteString(`<input checked="" disabled="" type="checkbox">`)
		} else {
			_, _ = w.WriteString(`<input disabled="" type="checkbox">`)
		}
		return ast.WalkContinue, nil
	}
	st.tasks++
	label := taskLabel(node, source)
	verb := "Marcar"
	checked := "false"
	if box.IsChecked {
		verb, checked = "Desmarcar", "true"
	}
	_, _ = w.WriteString(`<button class="casilla" type="submit" form="` + escAttr(st.Tasks.ID) + `" name="n" value="` + strconv.Itoa(num) +
		`" role="checkbox" aria-checked="` + checked + `" aria-label="` + escAttr(label) + `" title="` + verb + ` la tarea">`)
	_, _ = w.WriteString(`<svg class="i" aria-hidden="true" focusable="false"><use href="` + escAttr(static.URL("iconos.svg")) + `#check"></use></svg></button>`)
	return ast.WalkContinue, nil
}

// taskLabel es el texto de la tarea (lo que sigue a la casilla en su línea), recortado, para el lector de pantalla.
func taskLabel(box ast.Node, source []byte) string {
	var b strings.Builder
	for s := box.NextSibling(); s != nil && b.Len() < 120; s = s.NextSibling() {
		_ = ast.Walk(s, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch v := n.(type) {
			case *ast.Text:
				b.Write(v.Segment.Value(source))
				if v.SoftLineBreak() || v.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *refNode:
				b.WriteString(v.tok.Raw)
			case *ast.String:
				b.Write(v.Value)
			case *mathNode:
				b.WriteString(v.source())
			}
			return ast.WalkContinue, nil
		})
	}
	label := strings.Join(strings.Fields(b.String()), " ")
	if r := []rune(label); len(r) > 100 {
		label = string(r[:99]) + "…"
	}
	if label == "" {
		label = "Tarea"
	}
	return label
}
