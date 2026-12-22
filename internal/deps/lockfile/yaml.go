package lockfile

import (
	"context"
	"strings"
)

const (
	maxYAMLDepth = 8
	// maxYAMLKey es la clave más larga que se mira. Los lectores vuelven a usar la clave en cada línea de debajo: sin tope, una
	// de varios MiB hace el coste cuadrático.
	maxYAMLKey = 2 << 10
)

// walkYAML lee el YAML de bloques que escriben pnpm y yarn: llama a visit con la ruta de claves y el valor de cada
// línea "clave: valor". No interpreta anclas, alias ni colecciones en línea (quedan como texto), así que no hay
// expansión posible; lo anidado más allá de maxYAMLDepth y las listas se ignoran, y una clave de más de maxYAMLKey se salta con
// todo lo que cuelga de ella (b queda recortado). visit no debe guardar keys.
func walkYAML(ctx context.Context, b *builder, data []byte, visit func(keys []string, value string)) error {
	var indents []int
	var keys []string
	skip := -1 // sangría de la clave que se está saltando
	return eachLine(ctx, data, func(line string) {
		indent, text := indentOf(line)
		if text == "" || text[0] == '#' || text == "-" || strings.HasPrefix(text, "- ") {
			return
		}
		if skip >= 0 && indent > skip {
			return
		}
		skip = -1
		if indent == 0 && (text == "---" || strings.HasPrefix(text, "--- ")) {
			indents, keys = indents[:0], keys[:0]
			return
		}
		key, value, ok := splitYAML(text)
		if !ok {
			return
		}
		if len(key) > maxYAMLKey {
			skip, b.truncated = indent, true
			return
		}
		for len(indents) > 0 && indents[len(indents)-1] >= indent {
			indents, keys = indents[:len(indents)-1], keys[:len(keys)-1]
		}
		if len(indents) >= maxYAMLDepth {
			return
		}
		indents, keys = append(indents, indent), append(keys, key)
		visit(keys, value)
	})
}

func splitYAML(text string) (key, value string, ok bool) {
	if text[0] == '"' || text[0] == '\'' {
		key, rest, ok := unquote(text)
		if !ok {
			return "", "", false
		}
		rest, ok = strings.CutPrefix(strings.TrimLeft(rest, " "), ":")
		if !ok {
			return "", "", false
		}
		return key, yamlScalar(rest), true
	}
	if key, value, ok := strings.Cut(text, ": "); ok {
		return key, yamlScalar(value), true
	}
	if key, ok := strings.CutSuffix(text, ":"); ok {
		return key, "", true
	}
	return "", "", false
}

func yamlScalar(s string) string {
	s = strings.TrimSpace(s)
	if inner, _, ok := unquote(s); ok {
		return inner
	}
	return s
}
