package md

// Los datos de cabecera de un documento (front matter): el bloque YAML entre «---» con que empiezan muchos `.md`. Sin esto sale
// como una raya y un título hecho de «clave: valor»; aquí sale como una tabla, como en GitHub. Todo va escapado, no se siguen
// los alias (una referencia se enseña con su nombre) y lo que no sea un diccionario de YAML se deja como markdown.

import (
	"bytes"
	"html"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	maxFrontBytes = 16 << 10
	maxFrontKeys  = 50
	maxFrontValue = 500 // caracteres de un valor en su celda
	maxFrontDepth = 4
)

// splitFrontMatter separa los datos de cabecera del resto. ok es false si el documento no empieza por un bloque cerrado, dentro
// de los topes, que sea un diccionario de YAML.
func splitFrontMatter(src []byte) (table string, rest []byte, ok bool) {
	body := bytes.TrimPrefix(src, []byte("\uFEFF"))
	first, after, found := bytes.Cut(body, []byte("\n"))
	if !found || string(bytes.TrimRight(first, " \t\r")) != "---" {
		return "", nil, false
	}
	for at := 0; at <= maxFrontBytes && at < len(after); {
		line, next := after[at:], len(after)
		if i := bytes.IndexByte(line, '\n'); i >= 0 {
			line, next = line[:i], at+i+1
		}
		if end := string(bytes.TrimRight(line, " \t\r")); end == "---" || end == "..." {
			if at > maxFrontBytes {
				break
			}
			if table = frontTable(after[:at]); table == "" {
				return "", nil, false
			}
			return table, after[next:], true
		}
		at = next
	}
	return "", nil, false
}

func frontTable(data []byte) string {
	var doc yaml.Node
	if yaml.Unmarshal(data, &doc) != nil || len(doc.Content) != 1 {
		return ""
	}
	m := doc.Content[0]
	if m.Kind != yaml.MappingNode || len(m.Content) == 0 || len(m.Content) > 2*maxFrontKeys {
		return ""
	}
	var b strings.Builder
	b.WriteString(`<table tabindex="0" class="portadilla"><tbody>`)
	for i := 0; i+1 < len(m.Content); i += 2 {
		b.WriteString(`<tr><th scope="row">`)
		b.WriteString(html.EscapeString(cutRunes(frontValue(m.Content[i], 0))))
		b.WriteString("</th><td>")
		b.WriteString(html.EscapeString(cutRunes(frontValue(m.Content[i+1], 0))))
		b.WriteString("</td></tr>")
	}
	b.WriteString("</tbody></table>\n")
	return b.String()
}

// frontValue escribe un valor en una línea: las listas con comas y los diccionarios como «clave: valor».
func frontValue(n *yaml.Node, depth int) string {
	switch {
	case n.Kind == yaml.AliasNode:
		return "*" + n.Value
	case n.Kind == yaml.ScalarNode:
		return n.Value
	case depth >= maxFrontDepth:
		return "…"
	}
	var b strings.Builder
	step := 1
	if n.Kind == yaml.MappingNode {
		step = 2
	}
	for i := 0; i+step-1 < len(n.Content) && b.Len() <= 4*maxFrontValue; i += step {
		if i > 0 {
			b.WriteString(", ")
		}
		v := frontValue(n.Content[i], depth+1)
		if step == 2 {
			v += ": " + frontValue(n.Content[i+1], depth+1)
		} else if n.Content[i].Kind != yaml.ScalarNode {
			v = "(" + v + ")"
		}
		b.WriteString(v)
	}
	return b.String()
}

func cutRunes(s string) string {
	n := 0
	for i := range s {
		if n == maxFrontValue {
			return s[:i] + "…"
		}
		n++
	}
	return s
}
