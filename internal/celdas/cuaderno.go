package celdas

import (
	"bytes"
	"context"
	"encoding/base64"
	"image"
	_ "image/jpeg" // para medir las imágenes de las salidas
	_ "image/png"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/imaging"
	"jighub/internal/notebook"
	"jighub/internal/textos"
)

// Topes de la comparación de cuadernos. Los de lectura (celdas, salidas, texto, imágenes) son los de internal/notebook.
const (
	maxCellsSent    = 200
	maxLinesSent    = 4000
	maxLinesPerCell = 2000 // líneas de una celda que se comparan
	maxOneSide      = 200  // líneas que se mandan de una celda nueva o quitada
	maxLinesAligned = 40_000
	maxTextSent     = 1 << 20
	maxImagesSent   = 6 << 20 // en base64
	maxPixels       = 40_000_000
	lineRunes       = 4000
	outputRunes     = 4000
	lineContext     = 3
	maxMarkdownSrc  = 64 << 10 // fuente de una celda de texto que se llega a pintar, por lado
	maxAttachments  = 50
)

// NB es la comparación de dos cuadernos. Las cuentas son de todas las celdas aunque no todas se manden.
type NB struct {
	Cells   []NBCell `json:"cells"`
	Added   int      `json:"added"`
	Removed int      `json:"removed"`
	Changed int      `json:"changed"`
}

// NBCell es una celda: A es su posición de antes y B la de ahora (desde 1). En un «gap», N son las celdas sin cambios.
// Outputs dice que las salidas cambiaron; Before y After son las de cada lado.
type NBCell struct {
	Op      string `json:"op,omitempty"`
	Type    string `json:"type,omitempty"`
	A       int    `json:"a,omitempty"`
	B       int    `json:"b,omitempty"`
	N       int    `json:"n,omitempty"`
	Lines   []Line `json:"lines,omitempty"`
	Outputs bool   `json:"outputs,omitempty"`
	Before  []Out  `json:"before,omitempty"`
	After   []Out  `json:"after,omitempty"`
	// MDBefore y MDAfter son el markdown de una celda de texto ya pintado y limpio. Los pone solo la web, a partir de la
	// fuente y las imágenes pegadas de cada lado, que no viajan.
	MDBefore  string            `json:"md_before,omitempty"`
	MDAfter   string            `json:"md_after,omitempty"`
	SrcBefore string            `json:"-"`
	SrcAfter  string            `json:"-"`
	AttBefore map[string]string `json:"-"`
	AttAfter  map[string]string `json:"-"`
}

// Line es una línea del código o del texto de una celda. En un «gap», N son las líneas sin cambios; en un «more», las que no
// se mandan de una celda nueva o quitada.
type Line struct {
	Op string `json:"op,omitempty"`
	T  string `json:"t,omitempty"`
	N  int    `json:"n,omitempty"`
}

// Out es una salida: texto, error, imagen (data: URI de PNG, JPEG o GIF ya comprobada) o una nota que dice por qué no se ve.
type Out struct {
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
	Src  string `json:"src,omitempty"`
}

type nbBudget struct {
	lines, aligned, text, images int
	cut                          bool // se llegó al tope de la comparación
	long                         bool // alguna celda se comparó o se mandó solo en parte
}

type porWeb struct{}

var es = idioma.Con(context.Background(), "es")

// ForWeb marca que la comparación es para la web: sus avisos salen en el idioma de ctx. Sin la marca salen en español, que es
// lo que leen la API, MCP y jh.
func ForWeb(ctx context.Context) context.Context { return context.WithValue(ctx, porWeb{}, true) }

// say es el contexto con el que se escriben los avisos.
func say(ctx context.Context) context.Context {
	if ctx.Value(porWeb{}) != nil {
		return ctx
	}
	return es
}

// Notebooks compara dos .ipynb. nil es «no existe».
func Notebooks(ctx context.Context, before, after []byte) Result {
	res := Result{Kind: "cuaderno"}
	read := func(data []byte, unread idioma.Con1[string], tooBig idioma.Con1[int]) (*notebook.Notebook, bool) {
		if data == nil {
			return &notebook.Notebook{}, true
		}
		nb, err := notebook.Parse(data)
		if err != nil {
			res.Why = unread.T(say(ctx), notebook.Message(say(ctx), err))
			return nil, false
		}
		if nb.Total > len(nb.Cells) {
			res.Why = tooBig.T(say(ctx), notebook.MaxCells)
			return nil, false
		}
		return nb, true
	}
	old, ok := read(before, textos.CodigoEditarAntesNoCuad, textos.CodigoEditarAntesGrande)
	if !ok {
		return res
	}
	cur, ok := read(after, textos.CodigoEditarAhoraNoCuad, textos.CodigoEditarAhoraGrande)
	if !ok {
		return res
	}
	compareNotebooks(ctx, &res, old, cur)
	return res
}

// compareNotebooks alinea las celdas de dos cuadernos ya leídos (o los bloques de dos documentos, documento.go).
func compareNotebooks(ctx context.Context, res *Result, old, cur *notebook.Notebook) {
	ids := intern{}
	keys := func(cells []notebook.Cell) []int32 {
		out := make([]int32, len(cells))
		for i, c := range cells {
			out[i] = ids.id(c.Type + "\x00" + c.Source)
		}
		return out
	}
	sets := func(cells []notebook.Cell) []map[string]bool {
		out := make([]map[string]bool, len(cells))
		for i, c := range cells {
			m := map[string]bool{}
			for _, l := range strings.SplitN(c.Source, "\n", 201) {
				if l = strings.TrimSpace(l); l != "" && len(m) < 200 {
					m[l] = true
				}
			}
			out[i] = m
		}
		return out
	}
	oldSets, curSets := sets(old.Cells), sets(cur.Cells)
	steps, _, err := align(ctx, keys(old.Cells), keys(cur.Cells), func(i, j, dels, adds int) int {
		if old.Cells[i].Type != cur.Cells[j].Type {
			return 0
		}
		shared := 0
		for l := range oldSets[i] {
			if curSets[j][l] {
				shared++
			}
		}
		if n := max(len(oldSets[i]), len(curSets[j])); n > 0 && shared*10 >= n*3 {
			return 2 + shared
		}
		if dels == adds {
			return 1 // tantas quitadas como nuevas en el mismo sitio: cada una es la de su posición
		}
		return 0
	})
	if err != nil {
		res.Why = textos.CodigoEditarCeldasCaras.T(say(ctx))
		return
	}
	document := res.Kind == "documento"

	out := &NB{Cells: []NBCell{}}
	res.Notebook = out
	budget := &nbBudget{}
	gap, total := 0, 0
	hidden := hasHidden(old) || hasHidden(cur)
	flush := func() {
		if gap > 0 {
			out.Cells = append(out.Cells, NBCell{Op: opGap, N: gap})
			gap = 0
		}
	}
	for _, s := range steps {
		cell := NBCell{A: s.i + 1, B: s.j + 1}
		var x, y notebook.Cell
		if s.i >= 0 {
			x = old.Cells[s.i]
			cell.Type = x.Type
		}
		if s.j >= 0 {
			y = cur.Cells[s.j]
			cell.Type = y.Type
		}
		cell.Outputs = !slices.EqualFunc(x.Outputs, y.Outputs, sameOutput) || x.MoreOutputs != y.MoreOutputs
		switch {
		case s.i < 0:
			cell.Op = opAdd
			out.Added++
		case s.j < 0:
			cell.Op = opDel
			out.Removed++
		case !s.same || cell.Outputs:
			cell.Op = opMod
			out.Changed++
		default:
			gap++
			continue
		}
		total++
		if len(out.Cells) >= maxCellsSent || budget.lines >= maxLinesSent || budget.text >= maxTextSent {
			budget.cut = true
			continue
		}
		flush()
		if s.i >= 0 && x.Type == "markdown" {
			cell.SrcBefore, cell.AttBefore = paintable(ctx, res, x)
		}
		if s.j >= 0 && y.Type == "markdown" {
			cell.SrcAfter, cell.AttAfter = paintable(ctx, res, y)
		}
		switch {
		case s.i < 0:
			cell.Lines = budget.oneSide(y.Source, opAdd)
		case s.j < 0:
			cell.Lines = budget.oneSide(x.Source, opDel)
		case !s.same:
			cell.Lines = budget.diffLines(ctx, x.Source, y.Source)
		default:
			cell.Lines = budget.head(y.Source) // solo cambiaron las salidas: el principio dice qué celda es
		}
		if cell.Outputs {
			cell.Before, cell.After = budget.outputs(ctx, x, y)
		}
		out.Cells = append(out.Cells, cell)
	}
	if !budget.cut {
		flush()
	}
	tooLong, onlyStart := textos.CodigoEditarCuadernoCortado, textos.CodigoEditarCeldasLargas
	if document {
		tooLong, onlyStart = textos.CodigoEditarDocCortado, textos.CodigoEditarBloquesLargos
	}
	if budget.cut {
		addNote(res, tooLong.T(say(ctx), total))
	}
	if budget.long {
		addNote(res, onlyStart.T(say(ctx)))
	}
	if hidden {
		addNote(res, textos.CodigoEditarNoComparaHTML.T(say(ctx)))
	}
	switch {
	case total > 0:
	case document:
		addNote(res, textos.CodigoEditarNingunBloque.T(say(ctx)))
	default:
		addNote(res, textos.CodigoEditarNingunaCelda.T(say(ctx)))
	}
}

func hasHidden(nb *notebook.Notebook) bool {
	for _, c := range nb.Cells {
		if c.MoreOutputs > 0 {
			return true
		}
		for _, o := range c.Outputs {
			if o.Kind == notebook.OutHTML || o.Kind == notebook.OutOmit {
				return true
			}
		}
	}
	return false
}

// paintable da lo que la web necesita para pintar una celda de texto: su fuente y las imágenes pegadas que se pueden medir.
func paintable(ctx context.Context, res *Result, c notebook.Cell) (string, map[string]string) {
	if len(c.Source) > maxMarkdownSrc {
		note := textos.CodigoEditarTextoSinPintar
		if res.Kind == "documento" {
			note = textos.CodigoEditarBloqSinPintar
		}
		addNote(res, note.T(say(ctx)))
		return "", nil
	}
	var att map[string]string
	seen := 0
	for name, uri := range c.Attachments {
		if seen++; seen > maxAttachments {
			break
		}
		if _, b64, ok := strings.Cut(uri, ";base64,"); ok && drawable(b64) {
			if att == nil {
				att = map[string]string{}
			}
			att[name] = uri
		}
	}
	return c.Source, att
}

// sameOutput compara lo que se ve de dos salidas; el número de ejecución no cuenta.
func sameOutput(a, b notebook.Output) bool {
	return a.Kind == b.Kind && a.Stream == b.Stream && a.Text == b.Text && a.B64 == b.B64 && a.Name == b.Name && a.Value == b.Value
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	l := strings.SplitN(strings.TrimSuffix(s, "\n"), "\n", maxLinesPerCell+1)
	if len(l) > maxLinesPerCell {
		l = l[:maxLinesPerCell]
	}
	return l
}

// add pone una línea si queda presupuesto.
func (b *nbBudget) add(out []Line, op, text string) []Line {
	if b.lines >= maxLinesSent || b.text >= maxTextSent {
		b.cut = true
		return out
	}
	text, _ = clip(strings.TrimSuffix(text, "\r"), lineRunes)
	b.lines++
	b.text += len(text)
	return append(out, Line{Op: op, T: text})
}

func (b *nbBudget) oneSide(source, op string) []Line {
	lines := splitLines(source)
	var out []Line
	for i, l := range lines {
		if i == maxOneSide {
			b.long = true
			return append(out, Line{Op: "more", N: len(lines) - i})
		}
		out = b.add(out, op, l)
	}
	return out
}

func (b *nbBudget) head(source string) []Line {
	lines := splitLines(source)
	var out []Line
	for i, l := range lines {
		if i == lineContext {
			return append(out, Line{Op: opGap, N: len(lines) - i})
		}
		out = b.add(out, opSame, l)
	}
	return out
}

// diffLines da las líneas quitadas, nuevas y las tres de contexto a cada lado de un cambio.
func (b *nbBudget) diffLines(ctx context.Context, before, after string) []Line {
	x, y := splitLines(before), splitLines(after)
	if len(x) == maxLinesPerCell || len(y) == maxLinesPerCell {
		b.long = true
	}
	var steps []step
	if b.aligned+len(x)+len(y) <= maxLinesAligned {
		b.aligned += len(x) + len(y)
		ids := intern{}
		a, c := make([]int32, len(x)), make([]int32, len(y))
		for i, l := range x {
			a[i] = ids.id(l)
		}
		for i, l := range y {
			c[i] = ids.id(l)
		}
		steps, _, _ = align(ctx, a, c, nil)
	}
	if steps == nil { // sin presupuesto: lo de antes entero y después lo de ahora
		for i := range x {
			steps = append(steps, step{i: i, j: -1})
		}
		for j := range y {
			steps = append(steps, step{i: -1, j: j})
		}
	}
	show := make([]bool, len(steps))
	for k, s := range steps {
		if !s.same {
			for n := max(k-lineContext, 0); n <= min(k+lineContext, len(steps)-1); n++ {
				show[n] = true
			}
		}
	}
	var out []Line
	gap := 0
	for k, s := range steps {
		if !show[k] {
			gap++
			continue
		}
		if gap > 0 {
			out = append(out, Line{Op: opGap, N: gap})
			gap = 0
		}
		switch {
		case s.i < 0:
			out = b.add(out, opAdd, y[s.j])
		case s.j < 0:
			out = b.add(out, opDel, x[s.i])
		default:
			out = b.add(out, opSame, y[s.j])
		}
		if b.cut && b.lines >= maxLinesSent {
			return out
		}
	}
	if gap > 0 {
		out = append(out, Line{Op: opGap, N: gap})
	}
	return out
}

// outputs prepara las salidas de los dos lados. Dos textos que ocupan el mismo sitio se recortan dejando a la vista dónde difieren.
func (b *nbBudget) outputs(ctx context.Context, x, y notebook.Cell) (before, after []Out) {
	text := func(o notebook.Output) string {
		if o.Kind == notebook.OutError {
			return o.Name + ": " + o.Value + "\n" + o.Text
		}
		return o.Text
	}
	side := func(list, other []notebook.Output, first bool) []Out {
		var out []Out
		for i, o := range list {
			switch o.Kind {
			case notebook.OutText, notebook.OutError:
				var t string
				var cut bool
				switch {
				case i >= len(other) || other[i].Kind != o.Kind:
					t, cut = clip(text(o), outputRunes)
				case first:
					t, _, cut = clipPair(text(o), text(other[i]), outputRunes)
				default:
					_, t, cut = clipPair(text(other[i]), text(o), outputRunes)
				}
				if b.text+len(t) > maxTextSent {
					b.cut = true
					return out
				}
				b.text += len(t)
				kind := "texto"
				if o.Kind == notebook.OutError {
					kind = "error"
				}
				out = append(out, Out{Kind: kind, Text: t})
				if cut || o.Truncated {
					out = append(out, Out{Kind: "nota", Text: textos.CodigoEditarSalidaCortada.T(say(ctx))})
				}
			case notebook.OutImage:
				switch {
				case o.Mime == "image/svg+xml":
					out = append(out, Out{Kind: "nota", Text: textos.CodigoEditarSVG.T(say(ctx))})
				case !drawable(o.B64):
					out = append(out, Out{Kind: "nota", Text: textos.CodigoEditarImagenSinMedir.T(say(ctx))})
				case b.images+len(o.B64) > maxImagesSent:
					b.cut = true
					out = append(out, Out{Kind: "nota", Text: textos.CodigoEditarDemasiadasImg.T(say(ctx))})
				default:
					b.images += len(o.B64)
					out = append(out, Out{Kind: "imagen", Src: o.DataURI()})
				}
			default:
				out = append(out, Out{Kind: "nota", Text: notebook.NoteIn(say(ctx), o.Note)})
			}
		}
		return out
	}
	return side(x.Outputs, y.Outputs, true), side(y.Outputs, x.Outputs, false)
}

// drawable mide la imagen: unos pocos KB pueden descomprimirse en gigas en la pestaña. Lo que no se puede medir no se manda.
func drawable(b64 string) bool {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return false
	}
	w, h, _, ok := imaging.HeaderSize(raw)
	if !ok {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return false
		}
		w, h = cfg.Width, cfg.Height
	}
	return w > 0 && h > 0 && w <= maxPixels/h
}
