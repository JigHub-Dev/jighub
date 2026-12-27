package celdas

// La comparación como texto plano, para quien no tiene pantalla (herramientas MCP y «jh»). El contenido es de otra persona:
// cada salto de línea dentro de un valor se aplana o se sangra, para que no se confunda con las marcas del formato.

import (
	"context"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

var marks = map[string]string{opAdd: "+", opDel: "-", opMod: "±", opMov: "↕", opSame: " "}

var (
	cellWords  = map[string]idioma.Texto{opAdd: textos.CodigoEditarTxtAnadida, opDel: textos.CodigoEditarTxtQuitadaTipo, opMod: textos.CodigoEditarTxtCambiada}
	blockWords = map[string]idioma.Texto{opAdd: textos.CodigoEditarTxtAnadido, opDel: textos.CodigoEditarTxtQuitado, opMod: textos.CodigoEditarTxtCambiado}
)

// Text escribe la comparación entera, en español; las imágenes solo se nombran.
func (r Result) Text() string { return r.TextIn(es) }

// TextIn es Text en el idioma de ctx, para la web. Why y Notes van como se calcularon (ForWeb).
func (r Result) TextIn(ctx context.Context) string {
	var b strings.Builder
	if r.Why != "" {
		none := textos.CodigoEditarTxtSinCeldas
		if r.Kind == "documento" {
			none = textos.CodigoEditarTxtSinBloques
		}
		b.WriteString(none.T(ctx, flat(r.Why)) + "\n")
		return b.String()
	}
	for _, n := range r.Notes {
		b.WriteString(textos.CodigoEditarTxtNota.T(ctx, flat(n)) + "\n")
	}
	if r.Table != nil {
		r.Table.text(ctx, &b)
	}
	if r.Notebook != nil {
		r.Notebook.text(ctx, &b, r.Kind == "documento")
	}
	return b.String()
}

func flat(s string) string {
	return strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\r", "⏎", "\u2028", "⏎", "\u2029", "⏎").Replace(s)
}

func counts(ctx context.Context, b *strings.Builder, line idioma.Con3[int, int, int], added, removed, changed, moved int) {
	b.WriteString(line.T(ctx, added, removed, changed))
	if moved > 0 {
		b.WriteString(textos.CodigoEditarTxtMovidas.T(ctx, moved))
	}
	b.WriteString("\n")
}

func (t *Table) text(ctx context.Context, b *strings.Builder) {
	counts(ctx, b, textos.CodigoEditarTxtFilas, t.Added, t.Removed, t.Changed, t.Moved)
	names := make([]string, len(t.Cols))
	cols := make([]string, len(t.Cols))
	for i, c := range t.Cols {
		names[i] = flat(c.Name)
		if names[i] == "" {
			names[i] = textos.CodigoEditarTxtColumna.T(ctx, i+1)
		}
		cols[i] = names[i]
		switch c.Op {
		case opAdd:
			cols[i] += textos.CodigoEditarTxtNueva.T(ctx)
		case opDel:
			cols[i] += textos.CodigoEditarTxtQuitada.T(ctx)
		case opRen:
			cols[i] += textos.CodigoEditarTxtAntesNombre.T(ctx, flat(c.Old))
		case opMov:
			cols[i] += textos.CodigoEditarTxtMovidaDe.T(ctx, c.From)
		}
	}
	if len(cols) > 0 {
		b.WriteString(textos.CodigoEditarTxtColumnas.T(ctx, strings.Join(cols, " | ")) + "\n")
	}
	for _, r := range t.Rows {
		if r.Op == opGap {
			b.WriteString(textos.CodigoEditarTxtFilasIgual.T(ctx, r.N) + "\n")
			continue
		}
		n, was := r.B, ""
		switch {
		case r.B == 0:
			n = r.A
		case r.A > 0 && r.A != r.B:
			was = textos.CodigoEditarTxtAntesN.T(ctx, r.A)
		}
		b.WriteString(marks[r.Op] + " " + textos.CodigoEditarTxtFila.T(ctx) + " " + strconv.Itoa(n) + was + ":")
		for i, c := range r.Cells {
			name := ""
			if i < len(names) {
				name = names[i]
			}
			sep := " | "
			if i == 0 {
				sep = " "
			}
			b.WriteString(sep + name + "=")
			if c.C {
				b.WriteString(flat(c.O) + " → ")
			}
			b.WriteString(flat(c.T))
		}
		b.WriteString("\n")
	}
}

func (nb *NB) text(ctx context.Context, b *strings.Builder, document bool) {
	one, line, same, words, wasIn := textos.CodigoEditarTxtCelda, textos.CodigoEditarTxtCeldas, textos.CodigoEditarTxtCeldasIgual, cellWords, textos.CodigoEditarTxtEraLa
	if document {
		one, line, same, words, wasIn = textos.CodigoEditarTxtBloque, textos.CodigoEditarTxtBloques, textos.CodigoEditarTxtBloquesIgual, blockWords, textos.CodigoEditarTxtEraEl
	}
	counts(ctx, b, line, nb.Added, nb.Removed, nb.Changed, 0)
	for _, c := range nb.Cells {
		if c.Op == opGap {
			b.WriteString(same.T(ctx, c.N) + "\n")
			continue
		}
		n, was := c.B, ""
		switch {
		case c.B == 0:
			n, was = c.A, textos.CodigoEditarTxtPosAntes.T(ctx)
		case c.A > 0 && c.A != c.B:
			was = wasIn.T(ctx, c.A)
		}
		kind := words[c.Op].T(ctx)
		if !document { // un bloque de documento es siempre markdown: su tipo no se dice
			kind = flat(c.Type) + " · " + kind
		}
		b.WriteString("\n" + one.T(ctx) + " " + strconv.Itoa(n) + was + " · " + kind + "\n")
		for _, l := range c.Lines {
			switch l.Op {
			case opGap:
				b.WriteString(textos.CodigoEditarTxtLineasIgual.T(ctx, l.N) + "\n")
			case "more":
				b.WriteString(textos.CodigoEditarTxtLineasMas.T(ctx, l.N) + "\n")
			default:
				b.WriteString(marks[l.Op] + " " + flat(l.T) + "\n")
			}
		}
		if !c.Outputs {
			continue
		}
		if c.A > 0 {
			outputsText(ctx, b, textos.CodigoEditarTxtSalidaAntes.T(ctx), c.Before)
		}
		if c.B > 0 {
			outputsText(ctx, b, textos.CodigoEditarTxtSalidaAhora.T(ctx), c.After)
		}
	}
}

func outputsText(ctx context.Context, b *strings.Builder, label string, list []Out) {
	b.WriteString(label + ":\n")
	if len(list) == 0 {
		b.WriteString(textos.CodigoEditarTxtSinSalida.T(ctx) + "\n")
	}
	for _, o := range list {
		if o.Kind == "imagen" {
			b.WriteString(textos.CodigoEditarTxtImagen.T(ctx) + "\n")
			continue
		}
		for l := range strings.SplitSeq(strings.TrimRight(o.Text, "\n"), "\n") {
			b.WriteString("  | " + flat(l) + "\n")
		}
	}
}
