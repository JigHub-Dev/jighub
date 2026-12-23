package issueimport

// Dos cosas que la descarga en CSV de Jira trae fuera de las columnas que se eligen: la resolución, que dice si un cerrado
// se descartó, y los adjuntos, que quedan como enlaces al origen (el archivo no los lleva y no se piden).

import (
	"net/url"
	"slices"
	"strings"
)

const (
	maxCSVAttachments     = 20
	maxCSVAttachmentsText = 4 << 10
)

// csvDropped dice si la resolución («Won't Do», «Duplicate»…) es de algo que no se hizo.
func csvDropped(resolution string) bool {
	s := strings.ReplaceAll(strings.ToLower(resolution), "’", "'")
	return slices.Contains(csvDroppedStates, s)
}

// csvAttachment arma el enlace de una celda «fecha;autor;nombre;dirección» de Jira (o de una dirección sola). Vacío si la
// celda no lleva una dirección http.
func csvAttachment(cell string) string {
	parts := strings.Split(cell, ";")
	u, err := url.Parse(strings.TrimSpace(parts[len(parts)-1]))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return ""
	}
	name := ""
	if len(parts) > 1 {
		name = cleanLine(parts[len(parts)-2])
	}
	if name == "" {
		name = u.Path[strings.LastIndex(u.Path, "/")+1:]
	}
	if name == "" {
		name = u.Host
	}
	name = strings.NewReplacer("[", "(", "]", ")", "<", "(", ">", ")", `\`, "/").Replace(Clip(name, 120))
	link := strings.NewReplacer("(", "%28", ")", "%29", "<", "%3C", ">", "%3E").Replace(u.String())
	return "- [" + codeSpan(name) + "](" + link + ")"
}

// csvAttachments es la lista de adjuntos de una fila, con sus topes; vacía si no hay.
func csvAttachments(f *CSVFile, record []string) string {
	var out strings.Builder
	n := 0
	for i, h := range f.Header {
		if i >= len(record) || !strings.EqualFold(h, "attachment") && !strings.EqualFold(h, "adjunto") {
			continue
		}
		line := csvAttachment(record[i])
		if line == "" || n >= maxCSVAttachments || out.Len()+len(line) > maxCSVAttachmentsText {
			continue
		}
		out.WriteString("\n" + line)
		n++
	}
	return out.String()
}
