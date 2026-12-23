package main

// SDK de Python (sdk/python): sale de la misma especificación y de los mismos servicios y métodos que el de Go (collect, en
// gen.go). Aquí solo cambian los tipos y la forma de escribir los nombres.

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"jighub/internal/api"
)

// pyHeader es la cabecera de Go con comentarios de Python.
var pyHeader = strings.ReplaceAll(header, "//", "#")

// pyTyping son los nombres de `typing` que usa types_gen.py: un esquema no puede taparlos.
var pyTyping = []string{"Any", "Dict", "List", "Optional", "TypedDict"}

var pyKeywords = []string{
	"False", "None", "True", "and", "as", "assert", "async", "await", "break", "class", "continue", "def", "del", "elif", "else",
	"except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda", "nonlocal", "not", "or", "pass", "raise",
	"return", "try", "while", "with", "yield",
}

var (
	// Los nombres que llevan mayúsculas en medio o plural de siglas: sin esto saldrían open_api o list_i_ds.
	pyWords  = strings.NewReplacer("OpenAPI", "Openapi", "OAuth", "Oauth", "IDs", "Ids", "URLs", "Urls", "IPs", "Ips")
	wordEnd  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	acronymE = regexp.MustCompile(`([A-Z]+)([A-Z][a-z])`)
)

// snake pasa un nombre de Go a la forma de Python: ListAll → list_all, OpenAPI → openapi, SSOList → sso_list.
func snake(s string) string {
	s = pyWords.Replace(s)
	s = acronymE.ReplaceAllString(s, "${1}_${2}")
	s = wordEnd.ReplaceAllString(s, "${1}_${2}")
	return strings.ToLower(s)
}

// pyName evita las palabras reservadas: import → import_.
func pyName(s string) string {
	if slices.Contains(pyKeywords, s) {
		return s + "_"
	}
	return s
}

func pyIdent(s string) bool { return identRE.MatchString(s) && !slices.Contains(pyKeywords, s) }

// pyType es el tipo de un esquema. `ns` es el prefijo de los tipos con nombre ("T." fuera de types_gen.py); `inline` nombra
// un objeto sin nombre (nil: queda como diccionario).
func pyType(s *api.Schema, ns string, inline func(*api.Schema) string) string {
	if s == nil {
		return "Any"
	}
	var t string
	switch s.Kind {
	case "string":
		t = "str" // las fechas viajan como texto RFC 3339
	case "integer":
		t = "int"
	case "number":
		t = "float"
	case "boolean":
		t = "bool"
	case "array":
		var elem func(*api.Schema) string
		if inline != nil {
			elem = inline
		}
		t = "List[" + pyType(s.Elem, ns, elem) + "]"
	case "object":
		switch {
		case s.Map:
			t = "Dict[str, " + pyType(s.Elem, ns, inline) + "]"
		case s.Name != "":
			t = ns + typeName(s.Name)
		case len(s.Fields) > 0 && inline != nil:
			t = inline(s)
		default:
			t = "Dict[str, Any]"
		}
	default:
		return "Any"
	}
	if s.Nullable {
		t = "Optional[" + t + "]"
	}
	return t
}

func pyDoc(b *bytes.Buffer, indent, text string) {
	text = strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(text), `\`, `\\`), `"""`, `\"\"\"`)
	if strings.HasSuffix(text, `"`) {
		text += " "
	}
	lines := strings.Split(text, "\n")
	if len(lines) == 1 {
		fmt.Fprintf(b, "%s\"\"\"%s\"\"\"\n", indent, lines[0])
		return
	}
	fmt.Fprintf(b, "%s\"\"\"%s\n", indent, lines[0])
	for _, l := range lines[1:] {
		b.WriteString(strings.TrimRight(indent+l, " ") + "\n")
	}
	b.WriteString(indent + "\"\"\"\n")
}

// generatePython devuelve los archivos de sdk/python/jighub que salen de la especificación.
func generatePython(sp api.Spec) (map[string][]byte, error) {
	g := &generator{sp: sp}
	types := g.pyTypes()
	svcs := g.pyServices()
	if len(g.errs) > 0 {
		return nil, fmt.Errorf("sdkgen (Python): %s", strings.Join(g.errs, "\n"))
	}
	return map[string][]byte{"types_gen.py": types, "services_gen.py": svcs}, nil
}

func (g *generator) pyTypes() []byte {
	var names []string
	used := map[string]bool{}
	for n, s := range g.sp.Components {
		if g.wantComponent(n, s) {
			names = append(names, n)
			used[typeName(n)] = true
		}
	}
	sort.Strings(names)

	var b bytes.Buffer
	b.WriteString(pyHeader + "from __future__ import annotations\n\nfrom typing import Any, Dict, List, Optional, TypedDict\n")

	var class func(name, doc string, fields []api.Field)
	class = func(name, doc string, fields []api.Field) {
		type nested struct {
			name string
			s    *api.Schema
		}
		var pending []nested
		var required, optional []string
		var keys [2][]string // forma de llamada, para campos que no valen como identificador
		plain := true
		for _, f := range fields {
			t := pyType(f.Schema, "", func(s *api.Schema) string {
				n := name + camel(f.Name)
				for used[n] {
					n += "_"
				}
				used[n] = true
				pending = append(pending, nested{n, s})
				return n
			})
			plain = plain && pyIdent(f.Name)
			i, list := 1, &optional
			if f.Required {
				i, list = 0, &required
			}
			*list = append(*list, f.Name+": "+t)
			keys[i] = append(keys[i], strconv.Quote(f.Name)+": "+strconv.Quote(t))
		}

		switch {
		case !plain:
			all := append(slices.Clone(keys[0]), keys[1]...)
			fmt.Fprintf(&b, "\n\n# %s\n%s = TypedDict(%q, {%s}, total=False)\n", doc, name, name, strings.Join(all, ", "))
		default:
			base, total, own := "TypedDict", "", required
			if len(optional) > 0 {
				total, own = ", total=False", optional
				if len(required) > 0 {
					base = "_" + name + "Required"
					fmt.Fprintf(&b, "\n\nclass %s(TypedDict):\n    %s\n", base, strings.Join(required, "\n    "))
				}
			}
			fmt.Fprintf(&b, "\n\nclass %s(%s%s):\n", name, base, total)
			pyDoc(&b, "    ", doc)
			if len(own) > 0 {
				b.WriteString("\n    " + strings.Join(own, "\n    ") + "\n")
			}
		}
		for _, n := range pending {
			class(n.name, fmt.Sprintf("Objeto dentro de `%s`.", name), n.s.Fields)
		}
	}

	for _, n := range names {
		tn := typeName(n)
		if slices.Contains(pyTyping, tn) {
			g.failf("el esquema %q da el tipo %q, que tapa un tipo de Python: renómbralo en la API", n, tn)
		}
		class(tn, fmt.Sprintf("Esquema `%s` de la API.", n), g.sp.Components[n].Fields)
	}
	return b.Bytes()
}

func pyParamType(p api.Param) string {
	switch p.Type {
	case "integer":
		return "int"
	case "boolean":
		return "bool"
	}
	return "str"
}

func (g *generator) pyArg(name string, used map[string]bool, where string) string {
	n := pyName(identSep.ReplaceAllString(name, "_"))
	if n == "self" || n == "body" || n == "options" {
		n += "_"
	}
	if used[n] {
		g.failf("%s: dos parámetros dan el argumento %q", where, n)
	}
	used[n] = true
	return n
}

func (g *generator) pyServices() []byte {
	var classes, client bytes.Buffer
	for _, s := range g.collect() {
		prop, class := pyName(snake(s.def.Name)), s.def.Name+"Service"
		fmt.Fprintf(&client, "        self.%s = %s(self)\n", prop, class)
		fmt.Fprintf(&classes, "\n\nclass %s(Service):\n", class)
		pyDoc(&classes, "    ", fmt.Sprintf("Operaciones de «%s»: %s", oneLine(s.methods[0].op.Tag), oneLine(s.desc)))
		for _, m := range s.methods {
			g.pyMethod(&classes, prop, m)
		}
	}

	var b bytes.Buffer
	b.WriteString(pyHeader + "from __future__ import annotations\n\nfrom typing import Any, Dict, Iterator, List, Optional\n\n")
	if strings.Contains(classes.String(), "T.") {
		b.WriteString("from . import types_gen as T\n")
	}
	b.WriteString("from .page import Page, expand_path, page_of, paginate\n")
	b.WriteString("from .transport import RequestOptions, Service, Transport\n")
	b.Write(classes.Bytes())
	b.WriteString("\n\nclass GeneratedClient(Transport):\n")
	pyDoc(&b, "    ", "Un servicio por etiqueta de la especificación; `Client` los hereda.")
	b.WriteString("\n    def __init__(self) -> None:\n")
	b.Write(client.Bytes())
	return b.Bytes()
}

func (g *generator) pyMethod(b *bytes.Buffer, prop string, m *method) {
	op, name := m.op, pyName(snake(m.name))
	where := prop + "." + name

	used := map[string]bool{}
	var args, names, path, query []string
	for _, p := range m.paths {
		n := g.pyArg(p.Name, used, where)
		args, names = append(args, n+": str"), append(names, n)
		path = append(path, strconv.Quote(p.Name)+": "+n)
	}
	for _, p := range m.required {
		n := g.pyArg(p.Name, used, where)
		args, names = append(args, n+": "+pyParamType(p)), append(names, n)
		query = append(query, strconv.Quote(p.Name)+": "+n)
	}
	if op.Body != nil {
		args, names = append(args, "body: "+pyType(op.Body, "T.", nil)), append(names, "body")
	}
	sig := append([]string{"self"}, args...)
	sig = append(sig, "*")
	var doc []string
	for _, p := range m.optional {
		n := g.pyArg(p.Name, used, where)
		sig = append(sig, n+": Optional["+pyParamType(p)+"] = None")
		names = append(names, n+"="+n)
		query = append(query, strconv.Quote(p.Name)+": "+n)
		var about []string
		if p.Desc != "" {
			about = append(about, oneLine(p.Desc))
		}
		if len(p.Enum) > 0 {
			about = append(about, "Valores: "+strings.Join(p.Enum, ", ")+".")
		}
		if len(about) > 0 {
			doc = append(doc, "`"+n+"`: "+strings.Join(about, " "))
		}
	}
	sig = append(sig, "options: Optional[RequestOptions] = None")

	ret, elem := "Any", ""
	switch {
	case m.page != nil:
		elem = pyType(m.page, "T.", nil)
		ret = "Page[" + elem + "]"
	case op.NoContent:
		ret = "None"
	case op.Resp != nil:
		ret = pyType(op.Resp, "T.", nil)
	}

	text := strings.TrimRight(op.Summary, ".") + "."
	if op.Desc != "" {
		text += "\n\n" + strings.TrimSpace(op.Desc)
	}
	if len(doc) > 0 {
		text += "\n\n" + strings.Join(doc, "\n")
	}

	call := []string{strconv.Quote(op.Method)}
	pathArgs := "{}"
	if len(path) > 0 {
		pathArgs = "{" + strings.Join(path, ", ") + "}"
	}
	call = append(call, fmt.Sprintf("expand_path(%q, %s)", op.Path, pathArgs))
	if len(query) > 0 {
		call = append(call, "query={"+strings.Join(query, ", ")+"}")
	}
	if op.Body != nil {
		call = append(call, "body=body")
	}
	call = append(call, "options=options")
	request := "self._c.request(" + strings.Join(call, ", ") + ")"

	fmt.Fprintf(b, "\n    def %s(%s) -> %s:\n", name, strings.Join(sig, ", "), ret)
	pyDoc(b, "        ", text+"\n\n"+opNote(op))
	switch {
	case m.page != nil:
		fmt.Fprintf(b, "        return page_of(%s)\n", request)
	case ret == "None":
		fmt.Fprintf(b, "        %s\n", request)
	default:
		fmt.Fprintf(b, "        return %s\n", request)
	}

	if m.page != nil && hasCursor(m.optional) {
		again := slices.Clone(names)
		for i, a := range again {
			if a == "cursor=cursor" {
				again[i] = "cursor=next_cursor"
			}
		}
		again = append(again, "options=options")
		fmt.Fprintf(b, "\n    def %s_all(%s) -> Iterator[%s]:\n", strings.TrimSuffix(name, "_"), strings.Join(sig, ", "), elem)
		pyDoc(b, "        ", fmt.Sprintf("Recorre todas las páginas de `%s`: pide la siguiente cuando se acaba la anterior. `cursor` fija desde dónde empezar.", name))
		fmt.Fprintf(b, "        return paginate(cursor, lambda next_cursor: self.%s(%s))\n", name, strings.Join(again, ", "))
	}
}
