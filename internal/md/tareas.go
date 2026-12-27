package md

import (
	"bytes"
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/static"
)

// Task es una casilla de un texto: si está marcada, el issue de este proyecto que la encabeza («- [ ] #12 …»; 0, ninguno) y su
// primera línea como se ve.
type Task struct {
	Checked bool
	Item    uint64
	Title   string
}

// maxTaskTitle es lo que cabe en el título de un issue (issues.cleanTitle).
const maxTaskTitle = 200

// ErrNoTask es lo que devuelve ToggleTask cuando el texto ya no tiene esa casilla (alguien lo editó).
var ErrNoTask = idioma.NuevoError(textos.EntregaCYaNoHayCasilla)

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

// TaskList devuelve las casillas de un texto en orden de aparición, con el mismo número que usan el render y ToggleTask.
func TaskList(ctx context.Context, src []byte) ([]Task, error) {
	if bytes.IndexByte(src, '[') < 0 || tooCostly(src) {
		return nil, nil
	}
	return ask(ctx, "md.tasklist", src, "", func() ([]Task, error) { return taskListHere(src) })
}

// taskListHere es TaskList en este proceso (ver aparte.go).
func taskListHere(src []byte) ([]Task, error) {
	var out []Task
	err := walkTasks(src, func(_ int, box *east.TaskCheckBox) {
		out = append(out, Task{Checked: box.IsChecked, Item: leadingItem(box, src), Title: taskTitle(box, src)})
	})
	return out, err
}

// LinkTask pone «#item» delante del texto de la casilla número n: la deja enlazada a ese issue sin tocar nada más.
func LinkTask(ctx context.Context, src string, n, item int) (string, error) {
	out, err := ask(ctx, "md.linktask", []byte(src), [2]int{n, item}, func() (toggled, error) { return linkTask(src, n, item) })
	if err != nil {
		return src, err
	}
	if !out.OK {
		return src, ErrNoTask
	}
	return out.Text, nil
}

func linkTask(src string, n, item int) (toggled, error) {
	pos, err := boxAt(src, n)
	if errors.Is(err, ErrNoTask) {
		return toggled{}, nil
	} else if err != nil {
		return toggled{}, err
	}
	if c := src[pos+1]; c == 'x' || c == 'X' { // una casilla marcada no se enlaza
		return toggled{}, nil
	}
	end := pos + 3
	ref := " #" + strconv.Itoa(item)
	if end < len(src) && !strings.ContainsRune(" \t\r\n", rune(src[end])) {
		ref += " "
	}
	return toggled{src[:end] + ref + src[end:], true}, nil
}

// leadingItem es el número del issue de este proyecto que encabeza la tarea; 0, ninguno.
func leadingItem(box ast.Node, source []byte) uint64 {
	for s := box.NextSibling(); s != nil; s = s.NextSibling() {
		switch v := s.(type) {
		case *ast.Text:
			if len(bytes.TrimSpace(v.Segment.Value(source))) == 0 && !v.SoftLineBreak() && !v.HardLineBreak() {
				continue
			}
		case *refNode:
			if v.tok.Kind == TokItem && v.tok.Qualifier() == "" {
				return v.tok.Num
			}
		}
		return 0
	}
	return 0
}

// taskTitle es la primera línea de la tarea tal como se ve, para el título de un issue: sin el HTML crudo ni los comentarios (no
// se pintan), sin imágenes y sin los caracteres que no se ven.
func taskTitle(box ast.Node, source []byte) string {
	var b strings.Builder
	done := false
	for s := box.NextSibling(); s != nil && !done; s = s.NextSibling() {
		_ = ast.Walk(s, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			switch v := n.(type) {
			case *ast.Image:
				return ast.WalkSkipChildren, nil
			case *ast.Text:
				val := v.Segment.Value(source)
				if !v.IsRaw() { // dentro de `código` las barras y las entidades se ven tal cual
					val = util.ResolveEntityNames(util.ResolveNumericReferences(util.UnescapePunctuations(val)))
				}
				b.Write(val)
				if v.SoftLineBreak() || v.HardLineBreak() {
					done = true
					return ast.WalkStop, nil
				}
			case *ast.AutoLink:
				b.Write(v.Label(source))
			case *ast.String:
				b.Write(v.Value)
			case *refNode:
				b.WriteString(v.tok.Raw)
			case *autolinkNode:
				b.WriteString(v.label)
			case *emojiNode:
				b.WriteString(v.glyph)
			case *mathNode:
				b.WriteString(v.source())
			}
			return ast.WalkContinue, nil
		})
	}
	title, _ := CopyableText(b.String())
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > maxTaskTitle {
		title = string(r[:maxTaskTitle-1]) + "…"
	}
	return title
}

// boxAt es dónde empieza en src la casilla número n («[ ]», «[x]» o «[X]»).
func boxAt(src string, n int) (int, error) {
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
		return 0, err
	}
	// La casilla ocupa el comienzo de la primera línea del texto del elemento: «[ ]», «[x]» o «[X]».
	if pos < 0 || pos+2 >= len(src) || src[pos] != '[' || src[pos+2] != ']' {
		return 0, ErrNoTask
	}
	return pos, nil
}

// toggleTaskHere es ToggleTask en este proceso (ver aparte.go).
func toggleTaskHere(src string, n int) (string, error) {
	pos, err := boxAt(src, n)
	if err != nil {
		return src, err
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
	// Enlazada a un sub-issue: la marca la pone el estado del sub-issue, no el texto, y no se marca a mano.
	if st != nil && len(st.Subs) > 0 {
		if item := leadingItem(node, source); item != 0 {
			if closed, ok := SubState(st.Subs, item); ok {
				writeLinkedTask(w, st.said(), item, closed)
				return ast.WalkContinue, nil
			}
		}
	}
	if st == nil || st.Tasks == nil || num == 0 {
		if box.IsChecked {
			_, _ = w.WriteString(`<input checked="" disabled="" type="checkbox">`)
		} else {
			_, _ = w.WriteString(`<input disabled="" type="checkbox">`)
		}
		return ast.WalkContinue, nil
	}
	st.tasks++
	said := st.said()
	label := taskLabel(said, node, source)
	verb := textos.EntregaCMarcarTarea
	checked := "false"
	if box.IsChecked {
		verb, checked = textos.EntregaCDesmarcarTarea, "true"
	}
	_, _ = w.WriteString(`<button class="casilla" type="submit" form="` + escAttr(st.Tasks.ID) + `" name="n" value="` + strconv.Itoa(num) +
		`" role="checkbox" aria-checked="` + checked + `" aria-label="` + escAttr(label) + `" title="` + escAttr(verb.T(said)) + `">`)
	_, _ = w.WriteString(taskIcon("check") + `</button>`)
	if st.Tasks.Convert != "" && !box.IsChecked && leadingItem(node, source) == 0 && taskTitle(node, source) != "" {
		convert := textos.EntregaCConvertirEnSub.T(said)
		_, _ = w.WriteString(`<button class="casilla-sub" type="submit" form="` + escAttr(st.Tasks.ID) + `" formaction="` + escAttr(st.Tasks.Convert) +
			`" name="n" value="` + strconv.Itoa(num) + `" aria-label="` + escAttr(convert+": "+label) + `" title="` + escAttr(convert) + `">` + taskIcon("list-tree") + `</button>`)
	}
	return ast.WalkContinue, nil
}

func taskIcon(name string) string {
	return `<svg class="i" aria-hidden="true" focusable="false"><use href="` + escAttr(static.URL("iconos.svg")) + `#` + name + `"></use></svg>`
}

// writeLinkedTask pinta la casilla de un sub-issue: marcada si está cerrado.
func writeLinkedTask(w util.BufWriter, said context.Context, item uint64, closed bool) {
	class, state := "casilla casilla-enlazada", textos.EntregaCSubAbierto
	if closed {
		class, state = class+" cerrada", textos.EntregaCSubCerrado
	}
	text := state.T(said, item)
	_, _ = w.WriteString(`<span class="` + class + `" role="img" aria-label="` + text + `" title="` + text + `: ` + textos.EntregaCSigueSuEstado.T(said) + `">` + taskIcon("check") + `</span>`)
}

// taskLabel es el texto de la tarea (lo que sigue a la casilla en su línea), recortado, para el lector de pantalla.
func taskLabel(said context.Context, box ast.Node, source []byte) string {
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
			case *autolinkNode:
				b.WriteString(v.label)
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
		label = textos.EntregaCTareaSinTitulo.T(said)
	}
	return label
}
