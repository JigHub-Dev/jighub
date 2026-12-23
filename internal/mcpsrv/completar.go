package mcpsrv

// completion/complete: lo que el cliente sugiere mientras se escribe el argumento de una plantilla de recurso o de un prompt.
// Cada tecla es como mucho una lectura de /api/v1 en nombre de quien pide: con sus permisos y su cupo, así que lo que no se ve
// no se sugiere. Un «no» de la API es «sin sugerencias», no un error.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/issues"
)

const (
	// completionMax es el tope de valores del protocolo, y el de una página de la API.
	completionMax = 100
	// completionPathMin: buscar archivos gasta hueco y cuota de búsqueda, así que con menos letras no se pide.
	completionPathMin = 2
)

// matches son las sugerencias de un argumento; more dice que puede haber más de las que van.
type matches struct {
	values []string
	more   bool
}

// add toma v si empieza por lo escrito (con prefix en minúsculas) y se puede enseñar tal cual.
func (m *matches) add(v, prefix string) {
	if strings.HasPrefix(strings.ToLower(v), prefix) {
		m.put(v)
	}
}

// put toma v si cabe. Lo escriben otras personas: un valor con caracteres que no se ven no se ofrece.
func (m *matches) put(v string) {
	if clean, hidden := issues.VisibleLine(v); v == "" || hidden || clean != v {
		return
	}
	if len(m.values) == completionMax {
		m.more = true
		return
	}
	m.values = append(m.values, v)
}

// completion es el CompletionHandler de una conexión: f decide qué prompts se ofrecen.
func (s *session) completion(f toolFilter) func(context.Context, *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
	return func(ctx context.Context, req *mcp.CompleteRequest) (*mcp.CompleteResult, error) {
		p := req.Params
		var given map[string]string
		if p.Context != nil {
			given = p.Context.Arguments
		}
		var m matches
		var err error
		switch p.Ref.Type {
		case "ref/prompt":
			offered := slices.ContainsFunc(prompts, func(x prompt) bool { return x.name == p.Ref.Name && x.offered(f) })
			if offered && p.Argument.Name == "project" {
				m, err = s.completeFullName(ctx, p.Argument.Value)
			}
		case "ref/resource":
			m, err = s.completeTemplate(ctx, p.Ref.URI, p.Argument.Name, p.Argument.Value, given)
		}
		var refused *apiError
		if errors.As(err, &refused) {
			m, err = matches{}, nil
		}
		if err != nil {
			return nil, err
		}
		return &mcp.CompleteResult{Completion: mcp.CompletionResultDetails{Values: m.values, HasMore: m.more}}, nil
	}
}

// completeTemplate completa una variable de una plantilla de recurso; given son las que el cliente ya resolvió.
func (s *session) completeTemplate(ctx context.Context, uri, name, value string, given map[string]string) (matches, error) {
	for _, k := range resourceKinds {
		if uri != resourceTemplate(k.kind, k.variable) {
			continue
		}
		switch name {
		case "org":
			return s.completeOrg(ctx, value)
		case "proyecto":
			return s.completeProject(ctx, given["org"], value)
		}
		org, project := given["org"], given["proyecto"]
		if name != strings.Trim(k.variable, "{+}") || org == "" || project == "" {
			break
		}
		base, err := projectPath(org + "/" + project)
		if err != nil {
			break
		}
		switch k.kind {
		case "archivo":
			return s.completeFile(ctx, base, value)
		case "issue":
			return s.completeNumber(ctx, base+"/issues?q=&limit="+strconv.Itoa(completionMax), "number", value)
		case "propuesta":
			return s.completeNumber(ctx, base+"/proposals?state=all&limit="+strconv.Itoa(completionMax), "number", value)
		case "cambio":
			return s.completeNumber(ctx, base+"/changes?limit="+strconv.Itoa(completionMax), "tx", value)
		case "wiki":
			return s.completeWikiPage(ctx, base, value)
		}
	}
	return matches{}, nil
}

func (s *session) completeOrg(ctx context.Context, value string) (matches, error) {
	var d page[struct {
		Slug string `json:"slug"`
	}]
	var m matches
	if err := s.get(ctx, "/api/v1/orgs?limit="+strconv.Itoa(completionMax), &d); err != nil {
		return m, err
	}
	m.more = d.Next != ""
	for _, o := range d.Data {
		m.add(o.Slug, strings.ToLower(value))
	}
	return m, nil
}

type completedProject struct {
	Org  string `json:"org"`
	Slug string `json:"slug"`
}

// orgProjectsNamed pide los proyectos de una organización cuyo nombre lleva value; sin organización que valga, ninguno.
func (s *session) orgProjectsNamed(ctx context.Context, org, value string) (d page[completedProject], err error) {
	if _, bad := projectPath(org + "/x"); bad != nil || strings.Contains(org, "/") {
		return d, nil
	}
	q := url.Values{"limit": {strconv.Itoa(completionMax)}}
	if value != "" {
		q.Set("q", value)
	}
	err = s.get(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/projects?"+q.Encode(), &d)
	return d, err
}

// completeProject completa {proyecto}: sin la organización elegida no hay qué pedir.
func (s *session) completeProject(ctx context.Context, org, value string) (matches, error) {
	var m matches
	d, err := s.orgProjectsNamed(ctx, org, value)
	if err != nil {
		return m, err
	}
	m.more = d.Next != ""
	for _, p := range d.Data {
		m.add(p.Slug, strings.ToLower(value))
	}
	return m, nil
}

// completeFullName completa «organización/proyecto». Con la barra ya escrita mira en esa organización; sin ella, entre los
// primeros proyectos visibles, por el principio de la organización o del proyecto.
func (s *session) completeFullName(ctx context.Context, value string) (matches, error) {
	var m matches
	var d page[completedProject]
	var err error
	org, name, inOrg := strings.Cut(value, "/")
	if inOrg {
		d, err = s.orgProjectsNamed(ctx, org, name)
	} else {
		err = s.get(ctx, "/api/v1/projects?limit="+strconv.Itoa(completionMax), &d)
	}
	if err != nil {
		return m, err
	}
	m.more = d.Next != ""
	typed := strings.ToLower(value)
	for _, p := range d.Data {
		full := p.Org + "/" + p.Slug
		if !inOrg && strings.HasPrefix(strings.ToLower(p.Slug), typed) {
			m.put(full)
		} else {
			m.add(full, typed)
		}
	}
	return m, nil
}

// completeFile completa {+ruta} con «ir a archivo»: las rutas que llevan lo escrito, las más probables primero.
func (s *session) completeFile(ctx context.Context, base, value string) (matches, error) {
	var m matches
	typed := strings.TrimSpace(value)
	if utf8.RuneCountInString(typed) < completionPathMin {
		return m, nil
	}
	var d struct {
		Total int `json:"total"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	q := url.Values{"q": {typed}, "limit": {strconv.Itoa(completionMax)}}
	if err := s.get(ctx, base+"/files?"+q.Encode(), &d); err != nil {
		return m, err
	}
	m.more = d.Total > len(d.Files)
	for _, f := range d.Files {
		m.put(f.Path)
	}
	return m, nil
}

// completeNumber completa el número de un issue, una propuesta o un cambio @N entre los de la primera página de path; field es
// como lo llama esa lista. Lo escrito tiene que ser el principio de un número.
func (s *session) completeNumber(ctx context.Context, path, field, value string) (matches, error) {
	var m matches
	if value != "" && (value[0] == '0' || strings.Trim(value, "0123456789") != "") {
		return m, nil
	}
	var d page[map[string]json.RawMessage]
	if err := s.get(ctx, path, &d); err != nil {
		return m, err
	}
	m.more = d.Next != ""
	for _, x := range d.Data {
		m.add(string(x[field]), value)
	}
	return m, nil
}

// completeWikiPage completa {pagina} con las direcciones de la wiki.
func (s *session) completeWikiPage(ctx context.Context, base, value string) (matches, error) {
	var m matches
	var d page[struct {
		Slug string `json:"slug"`
	}]
	if err := s.get(ctx, base+"/wiki/pages?limit="+strconv.Itoa(completionMax), &d); err != nil {
		return m, err
	}
	m.more = d.Next != ""
	for _, p := range d.Data {
		m.add(p.Slug, strings.ToLower(value))
	}
	return m, nil
}
