package vbase

import "github.com/a-h/templ"

// LeftItem es algo que una cuenta deja puesto y que quien mira puede revisar.
type LeftItem struct {
	Href, Text string
	Project    string // la dirección del proyecto («/org/proyecto»); vacío si es de la organización
}

// ConfirmAttrs son los atributos de un botón que pregunta antes de quitar: con algo puesto, el diálogo lo lista
// (LeftDetail con ese mismo id).
func ConfirmAttrs(question, detailID string, items []LeftItem) templ.Attributes {
	a := templ.Attributes{"hx-confirm": question}
	if len(items) > 0 {
		a["data-detalle"] = detailID
	}
	return a
}

func withLabel(a templ.Attributes, label string) templ.Attributes {
	a["aria-label"] = label
	return a
}

// leftIn son los de un proyecto («/org/proyecto»).
func leftIn(items []LeftItem, project string) []LeftItem {
	var out []LeftItem
	for _, it := range items {
		if it.Project == project {
			out = append(out, it)
		}
	}
	return out
}
