package vcodigo

import (
	"context"
	"errors"
	"fmt"
	"github.com/yuin/goldmark/util"
	"jighub/internal/highlight"
	"jighub/internal/md"
	"jighub/internal/notebook"
	"jighub/internal/tabular"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"strings"
	"time"
)

const (
	MaxNotebookBytes = 8 << 20 // un notebook con gráficos pesa mucho más que 1 MiB
	tableRowsPerPage = 1000
	maxPageCells     = 50_000    // filas × columnas de una página de tabla: con muchas columnas entran menos filas
	ImageHeadBytes   = 512 << 10 // la cabecera de un JPEG con EXIF cabe de sobra
	SvgHeadBytes     = 32 << 10
	JsonMaxLines     = 10000
	cellMaxRunes     = 300 // lo que se manda al navegador de una celda de tabla
	cellTitleRunes   = 1000
)

// tableData es un CSV ya leído; se guarda por contenido.
type TableData struct {
	T         *tabular.Table
	Truncated bool // el archivo pasaba de 1 MiB y solo se leyó el principio
}

func CapitalizeEnd(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && !strings.HasSuffix(s, ".") {
		s += "."
	}
	return s
}

func TablePage(vm *vbase.FileVM, td *TableData, page int) *vbase.TableVM {
	t := td.T
	q := vm.V.Query
	sortable := vm.V.Sortable
	if !sortable {
		q = vbase.TableQuery{}
	}
	if q.Col > t.Cols {
		q.Col, q.Desc = 0, false
	}
	if q.In > t.Cols {
		q.In = 0
	}
	var order []int // nil: todas las filas en el orden del archivo
	total := len(t.Rows)
	if q.Filter != "" || q.Col > 0 {
		order = t.SelectIn(q.Filter, q.In, q.Col, q.Desc)
		total = len(order)
	}
	perPage := max(1, min(tableRowsPerPage, maxPageCells/max(t.Cols, 1)))
	pages := max(1, (total+perPage-1)/perPage)
	page = min(max(page, 1), pages)
	from := (page - 1) * perPage
	to := min(from+perPage, total)
	tv := &vbase.TableVM{Page: page, Pages: pages, Total: total, Lenient: t.Lenient, Truncated: td.Truncated, Sep: tabular.SepName(t.Sep), Query: q, All: len(t.Rows)}
	if total > 0 {
		tv.From, tv.To = from+1, to
	}
	for i, h := range t.Header {
		c := cell(h, false)
		if c.Empty {
			c.Text, c.Empty = "Columna "+strconv.Itoa(i+1), true
		}
		c.Num = t.Numeric[i]
		if sortable {
			c.Href, c.Sort = q.HeaderV(vm.L.File(vm.Path), i+1)
		}
		tv.Head = append(tv.Head, c)
	}
	for n := from; n < to; n++ {
		r := n
		if order != nil {
			r = order[n]
		}
		row := vbase.TRow{N: r + 1, Cells: make([]vbase.TCell, 0, t.Cols)}
		for i := range t.Cols {
			v := "" // una fila corta se completa aquí, solo para lo que se pinta
			if i < len(t.Rows[r]) {
				v = t.Rows[r][i]
			}
			row.Cells = append(row.Cells, cell(v, t.Numeric[i]))
		}
		tv.Rows = append(tv.Rows, row)
	}
	base := vm.L.File(vm.Path)
	if sortable {
		tv.Action, tv.Clear = base, base+vbase.TableQuery{Col: q.Col, Desc: q.Desc}.Encode(1)
	}
	tv.First = base + q.Encode(1)
	if page > 1 {
		tv.Prev = base + q.Encode(page-1)
	}
	if page < pages {
		tv.Next = base + q.Encode(page+1)
	}
	return tv
}

// cell prepara una celda: recorta las muy largas y deja el texto completo (con tope) en el título.
func cell(v string, num bool) vbase.TCell {
	c := vbase.TCell{Text: v, Num: num, Empty: strings.TrimSpace(v) == ""}
	if head, cut := FirstRunes(v, cellMaxRunes); cut {
		c.Text = head + "…"
	}
	if _, long := FirstRunes(v, 40); long || strings.ContainsAny(v, "\n\r") {
		c.Title = v
		if head, cut := FirstRunes(v, cellTitleRunes); cut {
			c.Title = head + "…"
		}
	}
	return c
}

// firstRunes devuelve los primeros n caracteres de s, sin copiarlo, y si quedó algo fuera.
func FirstRunes(s string, n int) (string, bool) {
	for i := range s {
		if n == 0 {
			return s[:i], true
		}
		n--
	}
	return s, false
}

func BuildNotebook(ctx context.Context, nb *notebook.Notebook, mo md.Options) *vbase.NBVM {
	out := &vbase.NBVM{Version: nb.Version, Lang: nb.Lang}
	if nb.Total > len(nb.Cells) {
		out.Notice = fmt.Sprintf("Se muestran las primeras %d de %s celdas. El resto está en la vista Código.", len(nb.Cells), vbase.Thousands(nb.Total))
	}
	// El resaltado tiene tope por celda y, además, para el cuaderno entero; las imágenes pegadas, un tope de lo que ocupan
	// repetidas (cada referencia copia la imagen entera en la página).
	mo.Ctx = ctx
	var spent, spentText time.Duration
	budget := MaxAttachmentHTML
	written := 0 // HTML de las celdas de texto ya pintadas
	left := MaxNotebookHTML
	full := false // no cabe más: se corta aquí
	for i, c := range nb.Cells {
		// Antes de pintar o partir en líneas: lo que la celda trae ya no cabe.
		if len(c.Source)+nbLineCost*strings.Count(c.Source, "\n") > left {
			full = true
			break
		}
		nc := vbase.NBCell{Index: i + 1, Type: c.Type, Exec: c.Exec}
		switch c.Type {
		case "markdown":
			// Pasado el tope del cuaderno, las que quedan salen como texto y ni se pintan.
			if written >= maxNotebookMarkdownHTML || spentText >= MaxNotebookHighlight {
				out.Cut = out.Cut || written < maxNotebookMarkdownHTML
				nc.Type, nc.Raw = "raw", c.Source
				break
			}
			start := time.Now()
			html, err := md.RenderWith([]byte(c.Source), mo)
			spentText += time.Since(start)
			written += len(html)
			out.Busy = out.Busy || errors.Is(err, md.ErrBusy) // no se guarda: otra vez puede pintarse
			if err != nil {
				nc.Type, nc.Raw = "raw", c.Source
			} else {
				var omitted bool
				if nc.HTML, omitted = Attach(html, c.Attachments, &budget); omitted {
					out.Notice = strings.TrimSpace(out.Notice + " Algunas imágenes pegadas se repiten demasiado y no se muestran.")
				}
			}
		case "code":
			out.Code++
			lang := nb.Lang
			if spent >= MaxNotebookHighlight {
				lang, out.Slow, out.Cut = "", true, true
			}
			start := time.Now()
			hl := highlight.LinesLang(ctx, lang, []byte(c.Source))
			out.Busy, out.Slow = out.Busy || hl.Busy, out.Slow || hl.Slow
			spent += time.Since(start)
			nc.Lines = strings.Join(hl.Lines, "\n")
		default:
			nc.Type, nc.Raw = "raw", c.Source
		}
		size := nbBlockCost + len(nc.HTML) + len(nc.Lines) + escapedLen(nc.Raw)
		if size > left {
			full = true
			break
		}
		left -= size
		for _, o := range c.Outputs {
			// El markdown y las fórmulas de una salida se pintan con los topes de las celdas de texto; si no, salen como texto.
			rich := ""
			out.Cut = out.Cut || o.Rich == "markdown" && written < maxNotebookMarkdownHTML && spentText >= MaxNotebookHighlight
			if o.Rich == "markdown" && written < maxNotebookMarkdownHTML && spentText < MaxNotebookHighlight {
				start := time.Now()
				html, err := md.RenderWith([]byte(o.Text), mo)
				spentText += time.Since(start)
				written += len(html)
				out.Busy = out.Busy || errors.Is(err, md.ErrBusy)
				if err == nil {
					rich = html
				}
			}
			// Se mide antes de armar la salida: el data: URI de una imagen es otra copia entera.
			size := nbBlockCost + escapedLen(o.Text) + escapedLen(o.Name) + escapedLen(o.Value) + escapedLen(o.Note)
			if rich != "" {
				size = nbBlockCost + len(rich) + escapedLen(o.Note)
			}
			if o.Kind == notebook.OutImage {
				size += len(o.B64)
			}
			if o.Table != nil {
				for _, row := range o.Table.Rows {
					for _, c := range row {
						size += nbCellCost + escapedLen(c.Text)
					}
				}
			}
			if size > left {
				full = true
				break
			}
			left -= size
			no := vbase.NBOut{Kind: o.Kind, Stream: o.Stream, Text: o.Text, Name: o.Name, Value: o.Value, Note: o.Note, Table: o.Table}
			if o.Table != nil && o.Table.Cut {
				no.Note = strings.TrimSpace(no.Note + " Tabla recortada.")
			}
			if o.Exec > 0 {
				no.Label = "Out [" + strconv.Itoa(o.Exec) + "]"
			}
			if o.Kind == notebook.OutImage {
				no.Src = o.DataURI()
			}
			if rich != "" {
				no.Kind, no.HTML, no.Text = "rico", rich, ""
			}
			if o.Kind == notebook.OutHTML {
				out.HasHTML = true
			}
			nc.Outputs = append(nc.Outputs, no)
		}
		if c.MoreOutputs > 0 && !full {
			nc.Outputs = append(nc.Outputs, vbase.NBOut{Kind: notebook.OutOmit, Note: "Esta celda trae " + vbase.PluralMiles(c.MoreOutputs, "salida más, que no se muestra.", "salidas más, que no se muestran.")})
		}
		out.Cells = append(out.Cells, nc)
		if full {
			break
		}
	}
	if full {
		out.Notice = strings.TrimSpace(out.Notice + " El notebook es demasiado grande para verlo entero: la vista se corta antes del final. El resto está en la vista Código.")
	}
	return out
}

// escapedLen es lo que ocupa s ya escapado en la página.
func escapedLen(s string) int {
	n := len(s)
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '<', '>':
			n += 3
		case '&', '\'', '"':
			n += 4
		}
	}
	return n
}

// maxNotebookHighlight es lo que un cuaderno dedica a colorear su código y, aparte, a pintar su texto. Las pruebas lo acortan.
var MaxNotebookHighlight = 3 * time.Second

const (
	// maxNotebookMarkdownHTML es lo que suman, como mucho, las celdas de texto de un cuaderno (más la última que entre).
	maxNotebookMarkdownHTML = 8 << 20
	MaxAttachmentHTML       = 12 << 20
	maxCellAttachments      = 50
	// maxNotebookHTML es lo que suma todo lo que sale de todas las celdas y sus salidas (la entrada la topa maxNotebookBytes).
	MaxNotebookHTML = 24 << 20
	nbBlockCost     = 512 // marcado que la página añade a cada celda y a cada salida
	nbLineCost      = 16  // memoria de cada línea de una celda al partirla
	nbCellCost      = 64  // marcado de cada celda de una tabla de salida
)

// attach pone en el HTML de una celda las imágenes pegadas (`attachment:nombre`), sin pasar de budget bytes en todo el
// cuaderno. omitted dice que alguna se quedó sin poner.
func Attach(out string, attachments map[string]string, budget *int) (string, bool) {
	omitted, n := false, 0
	for name, uri := range attachments {
		if n++; n > maxCellAttachments {
			return out, true
		}
		// Como lo escribe el renderizador de goldmark.
		ref := `"` + string(util.EscapeHTML(util.URLEscape([]byte("attachment:"+name), true))) + `"`
		times := strings.Count(out, ref)
		if times == 0 {
			continue
		}
		if times > *budget/(len(uri)+2) {
			omitted = true
			continue
		}
		*budget -= times * (len(uri) + 2)
		out = strings.ReplaceAll(out, ref, `"`+uri+`"`)
	}
	return out, omitted
}
