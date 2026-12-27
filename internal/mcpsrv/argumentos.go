package mcpsrv

// Argumentos mal puestos. El SDK los rechaza antes de llegar a la herramienta, con el texto de la biblioteca de esquemas
// («validating root: unexpected additional properties»): no dice qué admite la herramienta, y quien llama vuelve a probar a
// ciegas. Aquí se cambia por uno que sí lo dice, sacado del mismo esquema.

import (
	"context"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// argTypes guarda el tipo de la entrada de cada herramienta; su esquema solo se calcula si hay que explicar un error.
var argTypes sync.Map // string → reflect.Type

const badArguments = `validating "arguments": `

func (s *session) explainArguments(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		res, err := next(ctx, method, req)
		out, ok := res.(*mcp.CallToolResult)
		if err != nil || !ok || out == nil || !out.IsError || len(out.Content) == 0 {
			return res, err
		}
		said, ok := out.Content[0].(*mcp.TextContent)
		call, isCall := req.(*mcp.CallToolRequest)
		if !ok || !isCall || !strings.HasPrefix(said.Text, badArguments) {
			return res, err
		}
		if text := argumentsText(s.lang(), call.Params.Name, said.Text); text != "" {
			out.Content = []mcp.Content{&mcp.TextContent{Text: text}}
		}
		return out, nil
	}
}

var (
	schemaPath = regexp.MustCompile(`validating (/[^:]*): `)
	quoted     = regexp.MustCompile(`"([^"]*)"`)
	wrongType  = regexp.MustCompile(`type: .* has type "([^"]+)", want (?:one of )?"([^"]+)"`)
)

// likelyMeant son los nombres que se suelen poner en vez del que la herramienta usa.
var likelyMeant = map[string][]string{
	"number": {"issue", "proposal", "change", "discussion"}, "issue": {"number"}, "proposal": {"number"},
	"repo": {"project"}, "repository": {"project"}, "text": {"body", "question"}, "message": {"body", "motive"},
	"content": {"body"}, "comment": {"body"}, "id": {"number"}, "description": {"body"}, "reason": {"motive"},
}

// argumentsText explica el error del esquema de la herramienta name; vacío si no sabe leerlo.
func argumentsText(l idioma.Lengua, name, said string) string {
	kind, ok := argTypes.Load(name)
	if !ok {
		return ""
	}
	root, err := jsonschema.ForType(kind.(reflect.Type), &jsonschema.ForOptions{})
	if err != nil {
		return ""
	}
	// Las rutas van anidadas («validating root: validating /properties/files: …»): vale la última.
	at, node, where := root, "", ""
	if paths := schemaPath.FindAllStringSubmatch(said, -1); len(paths) > 0 {
		parts := strings.Split(strings.Trim(paths[len(paths)-1][1], "/"), "/")
		for i := 0; i < len(parts) && at != nil; i++ {
			switch {
			case parts[i] == "properties" && i+1 < len(parts):
				i++
				at = at.Properties[parts[i]]
				if where != "" {
					where += "."
				}
				where += parts[i]
			case parts[i] == "items":
				at = at.Items
				where += "[]"
			}
		}
		node = where
	}
	if at == nil {
		return ""
	}
	head := fmt.Sprintf(textos.MCPArgNoValidos.En(l), name)
	if m := wrongType.FindStringSubmatch(said); m != nil {
		return fmt.Sprintf(textos.MCPArgTipo.En(l), head, node, typeName(l, m[2]), typeName(l, m[1]))
	}
	var why []string
	names := func(after string) []string {
		var out []string
		if _, rest, found := strings.Cut(said, after); found {
			for _, m := range quoted.FindAllStringSubmatch(rest, -1) {
				out = append(out, m[1])
			}
		}
		return out
	}
	if missing := names("missing properties: "); len(missing) > 0 {
		closing, opening := "”, “", ""
		if l == idioma.ES {
			closing = "», «"
		}
		why = append(why, fmt.Sprintf(textos.MCPArgFalta.En(l), opening+strings.Join(missing, closing)))
	}
	for _, unknown := range names("unexpected additional properties ") {
		x := fmt.Sprintf(textos.MCPArgNoExiste.En(l), clip(unknown, 40))
		if hint := meant(l, at, unknown); hint != "" {
			x += " (" + hint + ")"
		}
		why = append(why, x)
	}
	if len(why) == 0 {
		return ""
	}
	of := name
	if node != "" {
		head += fmt.Sprintf(textos.MCPArgEn.En(l), node)
		of = fmt.Sprintf(textos.MCPArgCadaUno.En(l), strings.TrimSuffix(node, "[]"))
	}
	return head + ": " + strings.Join(why, "; ") + ".\n" + accepted(l, at, of)
}

// meant dice qué se habrá querido poner en vez de unknown.
func meant(l idioma.Lengua, at *jsonschema.Schema, unknown string) string {
	for k := range at.Properties {
		if strings.EqualFold(k, unknown) {
			return fmt.Sprintf(textos.MCPArgEs.En(l), k)
		}
	}
	var inside []string
	for k, p := range at.Properties {
		if p.Items != nil && p.Items.Properties[unknown] != nil {
			inside = append(inside, k)
		}
	}
	if len(inside) > 0 {
		slices.Sort(inside)
		return fmt.Sprintf(textos.MCPArgVaDentro.En(l), inside[0])
	}
	var like []string
	for _, k := range likelyMeant[strings.ToLower(unknown)] {
		if at.Properties[k] != nil {
			if l == idioma.ES {
				like = append(like, "«"+k+"»")
			} else {
				like = append(like, "“"+k+"”")
			}
		}
	}
	if len(like) > 0 {
		return fmt.Sprintf(textos.MCPArgQuiza.En(l), strings.Join(like, textos.MCPArgO.En(l)))
	}
	return ""
}

// accepted lista lo que admite un objeto del esquema, lo obligatorio delante.
func accepted(l idioma.Lengua, at *jsonschema.Schema, of string) string {
	var must, may []string
	for _, k := range at.PropertyOrder {
		p := at.Properties[k]
		if p == nil {
			continue
		}
		t := p.Type
		if t == "" {
			for _, x := range p.Types {
				if x != "null" {
					t = x
				}
			}
		}
		item := k
		if t != "string" && t != "" {
			item += " (" + typeName(l, t) + ")"
		}
		if slices.Contains(at.Required, k) {
			must = append(must, item)
		} else {
			may = append(may, item)
		}
	}
	out := fmt.Sprintf(textos.MCPArgAcepta.En(l), of)
	if len(must) > 0 {
		out += textos.MCPArgObligatorio.En(l) + strings.Join(must, ", ") + "."
	}
	if len(may) > 0 {
		out += textos.MCPArgOpcional.En(l) + strings.Join(may, ", ") + "."
	}
	return out
}

// typeName dice un tipo de JSON como se lee. «null, array» es una lista.
func typeName(l idioma.Lengua, t string) string {
	t = strings.TrimPrefix(t, "null, ")
	if said, ok := map[string]idioma.Texto{"string": textos.MCPTipoTexto, "integer": textos.MCPTipoEntero, "number": textos.MCPTipoNumero,
		"boolean": textos.MCPTipoSiNo, "array": textos.MCPTipoLista, "object": textos.MCPTipoObjeto}[t]; ok {
		return said.En(l)
	}
	return t
}
