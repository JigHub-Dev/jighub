package celdas

// La comparación como texto plano, para quien no tiene pantalla (herramientas MCP y «jh»). El contenido es de otra persona:
// cada salto de línea dentro de un valor se aplana o se sangra, para que no se confunda con las marcas del formato.

import (
	"strconv"
	"strings"
)

var marks = map[string]string{opAdd: "+", opDel: "-", opMod: "±", opMov: "↕", opSame: " "}

var cellWords = map[string]string{opAdd: "añadida", opDel: "quitada", opMod: "cambiada"}

// Text escribe la comparación entera; las imágenes solo se nombran.
func (r Result) Text() string {
	var b strings.Builder
	if r.Why != "" {
		by := "celdas"
		if r.Kind == "documento" {
			by = "bloques"
		}
		b.WriteString("Sin comparación por " + by + ": " + flat(r.Why) + "\n")
		return b.String()
	}
	for _, n := range r.Notes {
		b.WriteString("Nota: " + flat(n) + "\n")
	}
	if r.Table != nil {
		r.Table.text(&b)
	}
	if r.Notebook != nil {
		r.Notebook.text(&b, r.Kind == "documento")
	}
	return b.String()
}

func flat(s string) string {
	return strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\r", "⏎", "\u2028", "⏎", "\u2029", "⏎").Replace(s)
}

func counts(b *strings.Builder, noun string, added, removed, changed, moved int) {
	g := "a"
	if noun == "Bloques" {
		g = "o"
	}
	b.WriteString(noun + ": " + strconv.Itoa(added) + " añadid" + g + "s, " + strconv.Itoa(removed) + " quitad" + g + "s, " + strconv.Itoa(changed) + " cambiad" + g + "s")
	if moved > 0 {
		b.WriteString(", " + strconv.Itoa(moved) + " movidas")
	}
	b.WriteString("\n")
}

func (t *Table) text(b *strings.Builder) {
	counts(b, "Filas", t.Added, t.Removed, t.Changed, t.Moved)
	names := make([]string, len(t.Cols))
	cols := make([]string, len(t.Cols))
	for i, c := range t.Cols {
		names[i] = flat(c.Name)
		if names[i] == "" {
			names[i] = "columna " + strconv.Itoa(i+1)
		}
		cols[i] = names[i]
		switch c.Op {
		case opAdd:
			cols[i] += " (nueva)"
		case opDel:
			cols[i] += " (quitada)"
		case opRen:
			cols[i] += " (antes: " + flat(c.Old) + ")"
		case opMov:
			cols[i] += " (movida, antes era la " + strconv.Itoa(c.From) + ")"
		}
	}
	if len(cols) > 0 {
		b.WriteString("Columnas: " + strings.Join(cols, " | ") + "\n")
	}
	for _, r := range t.Rows {
		if r.Op == opGap {
			b.WriteString("  (" + strconv.Itoa(r.N) + " filas sin cambios)\n")
			continue
		}
		n, was := r.B, ""
		switch {
		case r.B == 0:
			n = r.A
		case r.A > 0 && r.A != r.B:
			was = " (antes " + strconv.Itoa(r.A) + ")"
		}
		b.WriteString(marks[r.Op] + " fila " + strconv.Itoa(n) + was + ":")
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

func (nb *NB) text(b *strings.Builder, document bool) {
	one, many, several := "Celda", "Celdas", "celdas"
	if document {
		one, many, several = "Bloque", "Bloques", "bloques"
	}
	counts(b, many, nb.Added, nb.Removed, nb.Changed, 0)
	for _, c := range nb.Cells {
		if c.Op == opGap {
			b.WriteString("(" + strconv.Itoa(c.N) + " " + several + " sin cambios)\n")
			continue
		}
		n, was := c.B, ""
		switch {
		case c.B == 0:
			n, was = c.A, " (posición de antes)"
		case c.A > 0 && c.A != c.B:
			was = " (antes era la " + strconv.Itoa(c.A) + ")"
		}
		kind := flat(c.Type) + " · " + cellWords[c.Op]
		if document {
			was, kind = strings.Replace(was, "era la ", "era el ", 1), strings.TrimSuffix(cellWords[c.Op], "a")+"o"
		}
		b.WriteString("\n" + one + " " + strconv.Itoa(n) + was + " · " + kind + "\n")
		for _, l := range c.Lines {
			switch l.Op {
			case opGap:
				b.WriteString("  (" + strconv.Itoa(l.N) + " líneas sin cambios)\n")
			case "more":
				b.WriteString("  (" + strconv.Itoa(l.N) + " líneas más que no se muestran)\n")
			default:
				b.WriteString(marks[l.Op] + " " + flat(l.T) + "\n")
			}
		}
		if !c.Outputs {
			continue
		}
		if c.A > 0 {
			outputsText(b, "Salida antes", c.Before)
		}
		if c.B > 0 {
			outputsText(b, "Salida ahora", c.After)
		}
	}
}

func outputsText(b *strings.Builder, label string, list []Out) {
	b.WriteString(label + ":\n")
	if len(list) == 0 {
		b.WriteString("  (sin salida)\n")
	}
	for _, o := range list {
		if o.Kind == "imagen" {
			b.WriteString("  (imagen)\n")
			continue
		}
		for l := range strings.SplitSeq(strings.TrimRight(o.Text, "\n"), "\n") {
			b.WriteString("  | " + flat(l) + "\n")
		}
	}
}
