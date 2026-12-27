package main

// SDK de TypeScript (sdk/typescript): sale de la misma especificación y de los mismos servicios y métodos que el de Go
// (collect, en gen.go). Aquí solo cambian los tipos y las mayúsculas.

import (
	"bytes"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"jighub/internal/api"
)

// tsGlobals son tipos propios de TypeScript que el SDK usa: un esquema no puede taparlos.
var tsGlobals = []string{"Array", "Record", "Promise", "String", "Number", "Boolean", "Object", "AsyncGenerator", "Uint8Array"}

// tsReserved no pueden ser nombres de argumento (o ya los usa la firma del método).
var tsReserved = []string{
	"arguments", "await", "break", "case", "catch", "class", "const", "continue", "debugger", "default", "delete", "do", "else",
	"enum", "eval", "export", "extends", "false", "finally", "for", "function", "if", "implements", "import", "in", "instanceof",
	"interface", "let", "new", "null", "package", "private", "protected", "public", "return", "static", "super", "switch", "this",
	"throw", "true", "try", "typeof", "var", "void", "while", "with", "yield", "body", "params", "options",
}

var identRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// lowerName pasa un nombre de Go a la forma de TypeScript: List → list, OpenAPI → openAPI, SSO → sso, APIKeys → apiKeys.
func lowerName(s string) string {
	if strings.HasPrefix(s, "IDs") {
		return "ids" + s[3:]
	}
	r := []rune(s)
	n := 0
	for n < len(r) && unicode.IsUpper(r[n]) {
		n++
	}
	if n > 1 && n < len(r) {
		n-- // la última mayúscula abre la palabra siguiente
	}
	for i := range n {
		r[i] = unicode.ToLower(r[i])
	}
	return string(r)
}

// opNote es la línea «GET /ruta. Permiso del token: …» de la documentación de un método, igual en todos los lenguajes.
func opNote(op api.Op) string {
	note := op.Method + " " + op.Path + "."
	if op.Perm != "" {
		note += " Permiso del token: `" + string(op.Perm) + "`"
		if op.Public {
			note += " (en un proyecto público se lee también sin token)"
		}
		note += "."
	}
	return note
}

func tsDoc(b *bytes.Buffer, indent, text string) {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(text, "*/", `*\/`)), "\n")
	if len(lines) == 1 {
		fmt.Fprintf(b, "%s/** %s */\n", indent, lines[0])
		return
	}
	b.WriteString(indent + "/**\n")
	for _, l := range lines {
		b.WriteString(strings.TrimRight(indent+" * "+l, " ") + "\n")
	}
	b.WriteString(indent + " */\n")
}

func tsKey(name string) string {
	if identRE.MatchString(name) {
		return name
	}
	return strconv.Quote(name)
}

// tsType es el tipo de un esquema. `ns` es el prefijo de los tipos con nombre ("T." fuera de types_gen.ts).
func tsType(s *api.Schema, ns string) string {
	if s == nil {
		return "unknown"
	}
	var t string
	switch s.Kind {
	case "string":
		t = "string" // las fechas viajan como texto RFC 3339
	case "integer", "number":
		t = "number"
	case "boolean":
		t = "boolean"
	case "array":
		elem := tsType(s.Elem, ns)
		if strings.HasSuffix(elem, " | null") {
			elem = "(" + elem + ")"
		}
		t = elem + "[]"
	case "object":
		switch {
		case s.Map:
			t = "Record<string, " + tsType(s.Elem, ns) + ">"
		case s.Name != "":
			t = ns + typeName(s.Name)
		case len(s.Fields) == 0:
			t = "Record<string, unknown>"
		default:
			var fields []string
			for _, f := range s.Fields {
				fields = append(fields, tsField(f, ns))
			}
			t = "{ " + strings.Join(fields, "; ") + " }"
		}
	default:
		return "unknown"
	}
	if s.Nullable {
		t += " | null"
	}
	return t
}

func tsField(f api.Field, ns string) string {
	opt := ""
	if !f.Required {
		opt = "?"
	}
	return tsKey(f.Name) + opt + ": " + tsType(f.Schema, ns)
}

// generateTS devuelve los archivos de sdk/typescript/src que salen de la especificación.
func generateTS(sp api.Spec) (map[string][]byte, error) {
	g := &generator{sp: sp}
	types := g.tsTypes()
	svcs := g.tsServices()
	if len(g.errs) > 0 {
		return nil, fmt.Errorf("sdkgen (TypeScript): %s", strings.Join(g.errs, "\n"))
	}
	return map[string][]byte{"types_gen.ts": types, "services_gen.ts": svcs}, nil
}

func (g *generator) tsTypes() []byte {
	var names []string
	for n, s := range g.sp.Components {
		if g.wantComponent(n, s) {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	var b bytes.Buffer
	b.WriteString(header)
	for _, n := range names {
		s, tn := g.sp.Components[n], typeName(n)
		if slices.Contains(tsGlobals, tn) {
			g.failf("el esquema %q da el tipo %q, que tapa un tipo de TypeScript: renómbralo en la API", n, tn)
		}
		tsDoc(&b, "", fmt.Sprintf("Esquema `%s` de la API.", n))
		if len(s.Fields) == 0 {
			fmt.Fprintf(&b, "export type %s = Record<string, unknown>;\n\n", tn)
			continue
		}
		fmt.Fprintf(&b, "export interface %s {\n", tn)
		for _, f := range s.Fields {
			fmt.Fprintf(&b, "  %s;\n", tsField(f, ""))
		}
		b.WriteString("}\n\n")
	}
	return append(bytes.TrimRight(b.Bytes(), "\n"), '\n')
}

func tsParamType(p api.Param) string {
	switch p.Type {
	case "integer":
		return "number"
	case "boolean":
		return "boolean"
	}
	if len(p.Enum) > 0 {
		var v []string
		for _, e := range p.Enum {
			v = append(v, strconv.Quote(e))
		}
		return strings.Join(v, " | ")
	}
	return "string"
}

func (g *generator) tsArg(p api.Param, used map[string]bool, where string) string {
	n := lowerName(camel(p.Name))
	if slices.Contains(tsReserved, n) {
		n += "Param"
	}
	if used[n] {
		g.failf("%s: dos parámetros dan el argumento %q", where, n)
	}
	used[n] = true
	return n
}

func (g *generator) tsServices() []byte {
	svcs := g.collect()
	var params, classes, client bytes.Buffer
	for _, s := range svcs {
		prop, class := lowerName(s.def.Name), s.def.Name+"Service"
		tsDoc(&client, "  ", oneLine(s.desc))
		fmt.Fprintf(&client, "  readonly %s: %s = new %s(this);\n", prop, class, class)

		tsDoc(&classes, "", fmt.Sprintf("Operaciones de «%s»: %s", oneLine(s.methods[0].op.Tag), oneLine(s.desc)))
		fmt.Fprintf(&classes, "export class %s {\n  protected readonly c: Transport;\n\n  constructor(c: Transport) {\n    this.c = c;\n  }\n", class)
		for _, m := range s.methods {
			g.tsMethod(&params, &classes, prop, m)
		}
		classes.WriteString("}\n\n")
	}

	var b bytes.Buffer
	b.WriteString(header)
	body := params.String() + classes.String()
	if strings.Contains(body, "T.") {
		b.WriteString("import type * as T from \"./types_gen.ts\";\n")
	}
	b.WriteString("import { expandPath, paginate, type Page } from \"./page.ts\";\n")
	b.WriteString("import type { RequestInput, RequestOptions, Transport } from \"./transport.ts\";\n\n")
	b.WriteString(body)
	b.WriteString("/** Un servicio por etiqueta de la especificación; `Client` los hereda. */\nexport abstract class GeneratedClient implements Transport {\n")
	b.Write(client.Bytes())
	b.WriteString("\n  abstract request<R>(method: string, path: string, input?: RequestInput, options?: RequestOptions): Promise<R>;\n}\n")
	return b.Bytes()
}

func (g *generator) tsMethod(params, b *bytes.Buffer, prop string, m *method) {
	op, name := m.op, lowerName(m.name)
	where := prop + "." + name
	if name == "constructor" {
		g.failf("%s: un método no puede llamarse constructor", where)
	}

	paramsType := ""
	if len(m.optional) > 0 {
		paramsType = m.svc.Name + m.name + "Params"
		tsDoc(params, "", fmt.Sprintf("Parámetros de consulta opcionales de `%s`; los que no se ponen no se mandan.", where))
		fmt.Fprintf(params, "export type %s = {\n", paramsType)
		for _, p := range m.optional {
			if p.Desc != "" {
				tsDoc(params, "  ", oneLine(p.Desc))
			}
			fmt.Fprintf(params, "  %s?: %s;\n", tsKey(p.Name), tsParamType(p))
		}
		params.WriteString("};\n\n")
	}

	used := map[string]bool{}
	var args, names, path, query []string
	for _, p := range m.paths {
		n := g.tsArg(p, used, where)
		args, names = append(args, n+": string"), append(names, n)
		if n == p.Name {
			path = append(path, n)
		} else {
			path = append(path, tsKey(p.Name)+": "+n)
		}
	}
	for _, p := range m.required {
		n := g.tsArg(p, used, where)
		args, names = append(args, n+": "+tsParamType(p)), append(names, n)
		if n == p.Name {
			query = append(query, n)
		} else {
			query = append(query, tsKey(p.Name)+": "+n)
		}
	}
	if op.Body != nil {
		args, names = append(args, "body: "+tsType(op.Body, "T.")), append(names, "body")
	}
	sig := slices.Clone(args)
	if paramsType != "" {
		sig = append(sig, "params?: "+paramsType)
		query = append([]string{"...params"}, query...)
	}
	sig = append(sig, "options?: RequestOptions")

	ret, elem := "unknown", ""
	switch {
	case m.page != nil:
		elem = tsType(m.page, "T.")
		ret = "Page<" + elem + ">"
		if hasExtras(op.Resp) {
			ret += " & " + tsType(op.Resp, "T.")
		}
	case op.NoContent:
		ret = "void"
	case op.Resp != nil:
		ret = tsType(op.Resp, "T.")
	}

	doc := strings.TrimRight(op.Summary, ".") + "."
	if op.Desc != "" {
		doc += "\n\n" + strings.TrimSpace(op.Desc)
	}
	b.WriteString("\n")
	tsDoc(b, "  ", doc+"\n\n"+opNote(op))

	var input []string
	if len(query) > 0 {
		input = append(input, "query: { "+strings.Join(query, ", ")+" }")
	}
	if op.Body != nil {
		input = append(input, "body")
	}
	in := "{}"
	if len(input) > 0 {
		in = "{ " + strings.Join(input, ", ") + " }"
	}
	pathArgs := "{}"
	if len(path) > 0 {
		pathArgs = "{ " + strings.Join(path, ", ") + " }"
	}
	fmt.Fprintf(b, "  async %s(%s): Promise<%s> {\n", name, strings.Join(sig, ", "), ret)
	fmt.Fprintf(b, "    return this.c.request(%q, expandPath(%q, %s), %s, options);\n  }\n", op.Method, op.Path, pathArgs, in)

	if m.page != nil && hasCursor(m.optional) {
		call := append(slices.Clone(names), "{ ...params, cursor }", "options")
		b.WriteString("\n")
		tsDoc(b, "  ", fmt.Sprintf("Recorre todas las páginas de `%s`: pide la siguiente cuando se acaba la anterior. `params.cursor` fija desde dónde empezar.", name))
		fmt.Fprintf(b, "  %sAll(%s): AsyncGenerator<%s, void, void> {\n", name, strings.Join(sig, ", "), elem)
		fmt.Fprintf(b, "    return paginate(params?.cursor, (cursor) => this.%s(%s));\n  }\n", name, strings.Join(call, ", "))
	}
}
