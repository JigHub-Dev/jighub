// Package openapi lee lo que se enseña de una descripción OpenAPI 3 o Swagger 2 (en JSON o YAML): operaciones, parámetros,
// respuestas y esquemas, ya reducidos a texto. No sigue referencias a otros archivos ni pide nada de fuera. El archivo lo
// escribe cualquiera: todo va con topes.
package openapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"jighub/internal/ajeno"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/yamlguard"
)

const (
	MaxBytes   = 1 << 20
	maxOps     = 500
	maxParams  = 50
	maxSchemas = 200
	maxFields  = 100
	maxRunes   = 500       // por texto
	maxText    = 512 << 10 // entre todos los textos
	maxDepth   = 4         // tipos anidados
	// Una referencia deja que cientos de operaciones compartan la misma lista: estos topes acotan lo que se recorre cada vez.
	maxList  = 200     // respuestas de una operación y tipos de un cuerpo
	maxKinds = 200_000 // tipos que se describen en todo el documento
	// yaml.v3 compara cada clave de un mapa con todas las demás (ver yamlguard).
	maxMapKeys = 10_000
)

// ErrNotAPI dice que el archivo no es una descripción OpenAPI que se pueda leer.
var ErrNotAPI = idioma.NuevoError(textos.ProyectoBaseBNoOpenAPI)

// Doc es lo que se enseña.
type Doc struct {
	Spec        string // «3.1.0», «2.0»
	Title       string
	Version     string
	Description string
	Servers     []string
	Groups      []Group
	Schemas     []Schema
	Ops         int
	Cut         bool // no salió todo
}

// Group son las operaciones de una etiqueta.
type Group struct {
	Name string
	Ops  []Op
}

// Label es Name en el idioma de ctx: el grupo de las operaciones sin etiqueta se traduce.
func (g Group) Label(ctx context.Context) string {
	if g.Name == textos.ProyectoBaseBSinEtiqueta.En(idioma.ES) {
		return textos.ProyectoBaseBSinEtiqueta.T(ctx)
	}
	return g.Name
}

// Op es una operación.
type Op struct {
	Method, Path         string
	Summary, Description string
	Deprecated           bool
	Params               []Field
	Body                 string // «application/json: Usuario»
	Responses            []Response
}

// Field es un parámetro o un campo de un esquema.
type Field struct {
	Name, In, Type, Description string
	Required                    bool
}

// Response es una respuesta posible.
type Response struct{ Code, Description, Type string }

// Schema es un esquema con nombre.
type Schema struct {
	Name, Type, Description string
	Fields                  []Field
}

var methods = []string{"get", "put", "post", "delete", "options", "head", "patch", "trace"}

type reader struct {
	root  map[string]any
	spent int
	kinds int
	cut   bool
}

// object es v como mapa, o nil.
func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

// normalize deja todos los mapas con claves de texto: YAML da claves que no lo son («200:»). Se hace una sola vez, al leer:
// convertir un mapa grande cada vez que una referencia pasa por él no termina.
func normalize(v any) any {
	switch x := v.(type) {
	case map[string]any:
		for k, y := range x {
			x[k] = normalize(y)
		}
	case map[any]any:
		out := make(map[string]any, len(x))
		for k, y := range x {
			out[fmt.Sprint(k)] = normalize(y)
		}
		return out
	case []any:
		for i, y := range x {
			x[i] = normalize(y)
		}
	}
	return v
}

// readYAML es yaml.Unmarshal de un documento sin mapas desmedidos ni claves repetidas. yaml.v3 corta las expansiones de alias
// desmedidas.
func readYAML(data []byte, v any) error {
	node, err := yamlguard.Parse(data, maxMapKeys)
	if err != nil || node.IsZero() {
		return err
	}
	return node.Decode(v)
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func keys(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

// text es v como texto, recortado y descontado del total.
func (r *reader) text(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = x
	case bool, int, int64, uint64, float64:
		s = fmt.Sprint(x)
	default:
		return ""
	}
	if len(s) > 4*maxRunes {
		// Un «!!binary» de YAML trae bytes cualesquiera: lo que no sea UTF-8 se quita de una pasada.
		s = strings.ToValidUTF8(s[:4*maxRunes], "") + "…"
	}
	if runes := []rune(s); len(runes) > maxRunes {
		s = string(runes[:maxRunes]) + "…"
	}
	if r.spent+len(s) > maxText {
		r.cut = true
		return ""
	}
	r.spent += len(s)
	return s
}

// refName es el último tramo de una referencia.
func refName(ref string) string { return ref[strings.LastIndexByte(ref, '/')+1:] }

// follow resuelve una referencia «#/a/b» del propio documento, una sola vez.
func (r *reader) follow(v any) map[string]any {
	m := object(v)
	ref, ok := m["$ref"].(string)
	if !ok {
		return m
	}
	path, ok := strings.CutPrefix(ref, "#/")
	if !ok || len(path) > 200 {
		return m
	}
	at := r.root
	for _, step := range strings.Split(path, "/") {
		at = object(at[strings.ReplaceAll(strings.ReplaceAll(step, "~1", "/"), "~0", "~")])
		if at == nil {
			return m
		}
	}
	return at
}

// kind es el tipo de un esquema en pocas palabras.
func (r *reader) kind(v any, depth int) string {
	m := object(v)
	if m == nil || depth > maxDepth {
		return ""
	}
	if r.kinds++; r.kinds > maxKinds {
		r.cut = true
		return ""
	}
	if ref, ok := m["$ref"].(string); ok {
		return r.text(refName(ref))
	}
	for _, k := range []string{"oneOf", "anyOf", "allOf"} {
		if parts := list(m[k]); len(parts) > 0 {
			var names []string
			for _, p := range parts[:min(len(parts), 6)] {
				if n := r.kind(p, depth+1); n != "" {
					names = append(names, n)
				}
			}
			sep := " | "
			if k == "allOf" {
				sep = " & "
			}
			return strings.Join(names, sep)
		}
	}
	t := r.text(m["type"])
	if l := list(m["type"]); len(l) > 0 { // 3.1 admite varios
		var names []string
		for _, p := range l[:min(len(l), 6)] {
			names = append(names, r.text(p))
		}
		t = strings.Join(names, " | ")
	}
	if t == "array" {
		return "[]" + r.kind(m["items"], depth+1)
	}
	if f := r.text(m["format"]); f != "" {
		t += " (" + f + ")"
	}
	if values := list(m["enum"]); len(values) > 0 {
		var names []string
		for _, p := range values[:min(len(values), 10)] {
			names = append(names, r.text(p))
		}
		if len(values) > 10 {
			names = append(names, "…")
		}
		t = strings.TrimSpace(t + " [" + strings.Join(names, ", ") + "]")
	}
	if t == "" && m["properties"] != nil {
		return "object"
	}
	return t
}

// content es el tipo de un cuerpo de la versión 3: «application/json: Usuario».
func (r *reader) content(v any) string {
	m := object(v)
	if len(m) > maxList {
		r.cut = true
		return "…"
	}
	var out []string
	for i, mime := range keys(m) {
		if i == 4 {
			out = append(out, "…")
			break
		}
		s := r.text(mime)
		if k := r.kind(object(m[mime])["schema"], 0); k != "" {
			s += ": " + k
		}
		out = append(out, s)
	}
	return strings.Join(out, ", ")
}

func (r *reader) op(method, path string, raw map[string]any, shared []any) (Op, string) {
	op := Op{Method: strings.ToUpper(method), Path: path, Summary: r.text(raw["summary"]), Description: r.text(raw["description"])}
	op.Deprecated, _ = raw["deprecated"].(bool)
	seen := map[string]bool{}
	own := list(raw["parameters"])
	if len(own) > maxList || len(shared) > maxList {
		own, shared = own[:min(len(own), maxList)], shared[:min(len(shared), maxList)]
		r.cut = true
	}
	for _, p := range append(slices.Clone(own), shared...) { // lo de la operación gana a lo de la ruta
		m := r.follow(p)
		name, in := r.text(m["name"]), r.text(m["in"])
		if name == "" || seen[in+"\x00"+name] {
			continue
		}
		if len(op.Params) == maxParams {
			r.cut = true
			break
		}
		seen[in+"\x00"+name] = true
		schema := m["schema"]
		if schema == nil {
			schema = m // en la versión 2 el tipo va en el propio parámetro
		}
		f := Field{Name: name, In: in, Type: r.kind(schema, 0), Description: r.text(m["description"])}
		f.Required, _ = m["required"].(bool)
		if in == "body" { // versión 2
			op.Body = r.kind(m["schema"], 0)
			continue
		}
		op.Params = append(op.Params, f)
	}
	if body := r.follow(raw["requestBody"]); body != nil {
		op.Body = r.content(body["content"])
	}
	responses := object(raw["responses"])
	if len(responses) > maxList {
		responses, r.cut = nil, true
	}
	for i, code := range keys(responses) {
		if i == maxParams {
			r.cut = true
			break
		}
		m := r.follow(responses[code])
		res := Response{Code: r.text(code), Description: r.text(m["description"]), Type: r.content(m["content"])}
		if res.Type == "" {
			res.Type = r.kind(m["schema"], 0)
		}
		op.Responses = append(op.Responses, res)
	}
	tag := ""
	if tags := list(raw["tags"]); len(tags) > 0 {
		tag = r.text(tags[0])
	}
	return op, tag
}

// Parse lee data. ErrNotAPI si no es una descripción OpenAPI o Swagger con rutas o esquemas.
func Parse(data []byte) (*Doc, error) {
	return ajeno.Analizar(context.Background(), "openapi", len(data), ajeno.Tope, ajeno.Plazo, func() (*Doc, error) { return parseHere(data) })
}

func parseHere(data []byte) (*Doc, error) {
	if len(data) > MaxBytes {
		return nil, ErrNotAPI
	}
	data = bytes.TrimPrefix(data, []byte("\uFEFF"))
	var raw any
	var err error
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '{' {
		err = json.Unmarshal(trimmed, &raw)
	} else {
		err = readYAML(data, &raw)
	}
	if err != nil {
		return nil, ErrNotAPI
	}
	r := &reader{root: object(normalize(raw))}
	d := &Doc{Spec: r.text(r.root["openapi"])}
	if d.Spec == "" {
		d.Spec = r.text(r.root["swagger"])
	}
	paths := object(r.root["paths"])
	schemas := object(object(r.root["components"])["schemas"])
	if schemas == nil {
		schemas = object(r.root["definitions"])
	}
	if d.Spec == "" || len(paths) == 0 && len(schemas) == 0 {
		return nil, ErrNotAPI
	}
	info := object(r.root["info"])
	d.Title, d.Version, d.Description = r.text(info["title"]), r.text(info["version"]), r.text(info["description"])
	for _, s := range list(r.root["servers"]) {
		if url := r.text(object(s)["url"]); url != "" && len(d.Servers) < 10 {
			d.Servers = append(d.Servers, url)
		}
	}
	if host := r.text(r.root["host"]); host != "" {
		d.Servers = append(d.Servers, host+r.text(r.root["basePath"]))
	}
	groups := map[string][]Op{}
	for _, path := range keys(paths) {
		item := r.follow(paths[path])
		for _, method := range methods {
			m := object(item[method])
			if m == nil {
				continue
			}
			if d.Ops == maxOps {
				r.cut = true
				break
			}
			op, tag := r.op(method, r.text(path), m, list(item["parameters"]))
			groups[tag] = append(groups[tag], op)
			d.Ops++
		}
	}
	for _, t := range list(r.root["tags"]) { // primero en el orden en que el documento las declara
		name := r.text(object(t)["name"])
		if ops := groups[name]; name != "" && ops != nil {
			d.Groups = append(d.Groups, Group{name, ops})
			delete(groups, name)
		}
	}
	rest := make([]string, 0, len(groups))
	for name := range groups {
		rest = append(rest, name)
	}
	slices.Sort(rest)
	for _, name := range rest {
		title := name
		if title == "" {
			title = textos.ProyectoBaseBSinEtiqueta.T(textos.ProyectoBaseBEnEspanol)
		}
		d.Groups = append(d.Groups, Group{title, groups[name]})
	}
	for i, name := range keys(schemas) {
		if i == maxSchemas {
			r.cut = true
			break
		}
		m := object(schemas[name])
		s := Schema{Name: r.text(name), Type: r.kind(m, 0), Description: r.text(m["description"])}
		required := map[string]bool{}
		for _, x := range list(m["required"]) {
			if n, ok := x.(string); ok {
				required[n] = true
			}
		}
		props := object(m["properties"])
		for j, p := range keys(props) {
			if j == maxFields {
				r.cut = true
				break
			}
			s.Fields = append(s.Fields, Field{Name: r.text(p), Type: r.kind(props[p], 0), Description: r.text(object(props[p])["description"]), Required: required[p]})
		}
		d.Schemas = append(d.Schemas, s)
	}
	d.Cut = r.cut
	return d, nil
}
