package mcpsrv

// Propiedades de los proyectos de una organización desde MCP (docs/diseno/propiedades-de-proyecto.md). Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

type propertiesListInput struct {
	Org     string `json:"org,omitempty" jsonschema:"la organización; con project no hace falta"`
	Project string `json:"project,omitempty" jsonschema:"org/proyecto: sus valores"`
	Match   string `json:"match,omitempty" jsonschema:"filtro nombre=valor: los proyectos de org que lo tienen; con nombre= los que no la tienen"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

type propertyInput struct {
	Org      string   `json:"org" jsonschema:"la organización"`
	Action   string   `json:"action" jsonschema:"create, edit o delete"`
	Name     string   `json:"name" jsonschema:"nombre de la propiedad"`
	NewName  string   `json:"new_name,omitempty" jsonschema:"edit: nombre nuevo"`
	Options  []string `json:"options,omitempty" jsonschema:"los valores que admite; sin ellos al crear, es de texto libre; en edit sustituyen la lista"`
	Required *bool    `json:"required,omitempty" jsonschema:"obligatoria al editar un proyecto"`
	Default  *string  `json:"default,omitempty" jsonschema:"el valor con el que nacen los proyectos nuevos"`
	idemInput
}

type projectPropertiesInput struct {
	Org        string            `json:"org" jsonschema:"la organización"`
	Projects   []string          `json:"projects" jsonschema:"nombres cortos de sus proyectos, hasta 100"`
	Properties map[string]string `json:"properties" jsonschema:"nombre y valor de cada una; el valor vacío la quita; las demás no cambian"`
}

type orgPropertyDef struct {
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Options  []string `json:"options,omitempty"`
	Required bool     `json:"required"`
	Default  string   `json:"default,omitempty"`
}

func orgAPIPath(org string) (string, error) {
	org = strings.Trim(strings.TrimSpace(org), "/")
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización, por ejemplo acme")
	}
	return "/api/v1/orgs/" + url.PathEscape(org), nil
}

func (s *session) listProperties(ctx context.Context, in propertiesListInput) (string, error) {
	if in.Project != "" {
		return s.projectPropertyValues(ctx, in)
	}
	base, err := orgAPIPath(in.Org)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	path := base + "/properties"
	if in.Match != "" {
		name, value, found := strings.Cut(in.Match, "=")
		if !found || name == "" {
			return "", errors.New("«match» se escribe nombre=valor (nombre= busca los que no la tienen)")
		}
		path = base + "/projects"
		q.Set("property", name+":"+value)
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	t := newText(ctx, in.textInput)
	next := ""
	if in.Match != "" {
		var pg page[struct {
			Slug        string `json:"slug"`
			Description string `json:"description"`
		}]
		if err := s.get(ctx, path, &pg); err != nil {
			return "", err
		}
		if len(pg.Data) == 0 {
			t.line("Ningún proyecto.")
			return t.finish(), nil
		}
		t.open()
		for _, p := range pg.Data {
			t.line("- %s %s", t.inline(p.Slug, 80), t.inline(p.Description, 100))
		}
		t.close()
		next = pg.Next
	} else {
		var pg page[orgPropertyDef]
		if err := s.get(ctx, path, &pg); err != nil {
			return "", err
		}
		if len(pg.Data) == 0 {
			t.line("No hay propiedades.")
			return t.finish(), nil
		}
		t.open()
		for _, p := range pg.Data {
			extra := ""
			if len(p.Options) > 0 {
				extra += " · valores: " + t.inline(strings.Join(p.Options, ", "), 400)
			}
			if p.Required {
				extra += " · obligatoria"
			}
			if p.Default != "" {
				extra += " · por omisión: " + t.inline(p.Default, 100)
			}
			t.line("- %s (%s)%s", t.inline(p.Name, 80), t.inline(p.Type, 10), extra)
		}
		t.close()
		next = pg.Next
	}
	if next != "" {
		t.line("Hay más: cursor=%s", next)
	}
	return t.finish(), nil
}

func (s *session) projectPropertyValues(ctx context.Context, in propertiesListInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Properties map[string]string `json:"properties"`
		Missing    []string          `json:"missing"`
	}
	if err := s.get(ctx, base+"/properties", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(out.Properties) == 0 && len(out.Missing) == 0 {
		t.line("%s no tiene propiedades puestas.", in.Project)
		return t.finish(), nil
	}
	names := make([]string, 0, len(out.Properties))
	for n := range out.Properties {
		names = append(names, n)
	}
	slices.Sort(names)
	t.line("Propiedades de %s:", in.Project)
	t.open()
	for _, n := range names {
		t.line("- %s = %s", t.inline(n, 80), t.inline(out.Properties[n], 200))
	}
	if len(out.Missing) > 0 {
		t.line("Obligatorias sin valor: %s", t.inline(strings.Join(out.Missing, ", "), 400))
	}
	t.close()
	return t.finish(), nil
}

func (s *session) manageProperty(ctx context.Context, in propertyInput) (string, error) {
	base, err := orgAPIPath(in.Org)
	if err != nil {
		return "", err
	}
	base += "/properties"
	if in.Name == "" || in.Name == "." || in.Name == ".." {
		return "", errors.New("«name» es el nombre de la propiedad")
	}
	one := base + "/" + url.PathEscape(in.Name)
	switch in.Action {
	case "create":
		def := orgPropertyDef{Name: in.Name, Type: "text", Required: in.Required != nil && *in.Required}
		if in.Default != nil {
			def.Default = *in.Default
		}
		if len(in.Options) > 0 {
			def.Type, def.Options = "list", in.Options
		}
		if err := s.post(ctx, base, def, nil); err != nil {
			return "", err
		}
		return "Creada la propiedad.", nil
	case "edit":
		// La API sustituye la definición entera: lo que no se diga se toma de la que hay, para no borrar valores sin querer.
		var pg page[orgPropertyDef]
		if err := s.get(ctx, base+"?limit=100", &pg); err != nil {
			return "", err
		}
		i := slices.IndexFunc(pg.Data, func(d orgPropertyDef) bool { return strings.EqualFold(d.Name, strings.TrimSpace(in.Name)) })
		if i < 0 {
			return "", errors.New("no existe esa propiedad: mira list_properties")
		}
		def := pg.Data[i]
		if in.NewName != "" {
			def.Name = in.NewName
		}
		if len(in.Options) > 0 {
			def.Options = in.Options
		}
		if in.Required != nil {
			def.Required = *in.Required
		}
		if in.Default != nil {
			def.Default = *in.Default
		}
		if err := s.call(ctx, http.MethodPut, one, def, nil); err != nil {
			return "", err
		}
		return "Cambiada la propiedad.", nil
	case "delete":
		if err := s.call(ctx, http.MethodDelete, one, nil, nil); err != nil {
			return "", err
		}
		return "Borrada la propiedad, con sus valores en todos los proyectos.", nil
	}
	return "", errors.New("«action» es create, edit o delete")
}

func (s *session) setProjectProperties(ctx context.Context, in projectPropertiesInput) (string, error) {
	base, err := orgAPIPath(in.Org)
	if err != nil {
		return "", err
	}
	if len(in.Projects) == 0 || len(in.Properties) == 0 {
		return "", errors.New("di los proyectos y las propiedades")
	}
	var rows []struct {
		Project string `json:"project"`
	}
	body := map[string]any{"projects": in.Projects, "properties": in.Properties}
	if err := s.call(ctx, http.MethodPatch, base+"/property-values", body, &rows); err != nil {
		return "", err
	}
	names := make([]string, 0, len(rows))
	for _, r := range rows {
		names = append(names, r.Project)
	}
	return "Propiedades puestas en: " + strings.Join(names, ", "), nil
}
