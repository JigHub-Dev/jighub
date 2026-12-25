package mcpsrv

// Filtros guardados de issues desde MCP (docs/diseno/FILTROS-GUARDADOS.md). Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

type issueFiltersInput struct {
	Project string  `json:"project,omitempty" jsonschema:"org/proyecto; sin él, tus búsquedas guardadas de todos los proyectos (las de /issues)"`
	Action  string  `json:"action,omitempty" jsonschema:"list (por omisión), create, edit, delete, alert o run (corre la búsqueda guardada y da sus issues)"`
	ID      string  `json:"id,omitempty" jsonschema:"el id del filtro, para edit, delete, alert y run"`
	Name    *string `json:"name,omitempty" jsonschema:"nombre, de 1 a 60 caracteres"`
	Query   *string `json:"query,omitempty" jsonschema:"la búsqueda de issues, como is:open etiqueta:error"`
	Shared  bool    `json:"shared,omitempty" jsonschema:"create: true lo hace del proyecto, para todos"`
	Pinned  *bool   `json:"pinned,omitempty" jsonschema:"fijado"`
	Alert   *bool   `json:"alert,omitempty" jsonschema:"alert: true enciende tu aviso, false lo apaga"`
	Cursor  string  `json:"cursor,omitempty" jsonschema:"list y run: el que dio la llamada anterior, para seguir"`
	textInput
	idemInput
}

type savedIssueFilter struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Query  string `json:"query"`
	Shared bool   `json:"shared"`
	Pinned bool   `json:"pinned"`
	Alert  bool   `json:"alert"`
	Paused bool   `json:"alert_paused"`
}

// issueFilter escribe un filtro: el nombre y la búsqueda los escribió alguien, así que va dentro de las marcas.
func (t *text) issueFilter(f savedIssueFilter) {
	marks := ""
	if f.Shared {
		marks += " · compartido"
	}
	if f.Pinned {
		marks += " · fijado"
	}
	switch {
	case f.Paused:
		marks += " · aviso en pausa: más de 500 resultados, estrecha la búsqueda"
	case f.Alert:
		marks += " · con aviso"
	}
	t.line("- %s «%s» %s%s", t.inline(f.ID, 40), t.inline(f.Name, 80), t.inline(f.Query, 500), marks)
}

func (s *session) issueFilters(ctx context.Context, in issueFiltersInput) (string, error) {
	if strings.TrimSpace(in.Project) == "" {
		return s.issueViews(ctx, in)
	}
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	base += "/issue-filters"
	switch in.Action {
	case "", "list":
		path := base
		if in.Cursor != "" {
			path += "?cursor=" + url.QueryEscape(in.Cursor)
		}
		var pg page[savedIssueFilter]
		if err := s.get(ctx, path, &pg); err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		if len(pg.Data) == 0 {
			t.line("No hay filtros guardados.")
			return t.finish(), nil
		}
		t.line("Filtros de issues de %s:", in.Project)
		t.open()
		for _, f := range pg.Data {
			t.issueFilter(f)
		}
		t.close()
		if pg.Next != "" {
			t.line("Hay más: cursor=%s", pg.Next)
		}
		return t.finish(), nil
	case "create":
		if in.Name == nil || in.Query == nil {
			return "", errors.New("para crear hacen falta name y query")
		}
		body := map[string]any{"name": *in.Name, "query": *in.Query, "shared": in.Shared, "pinned": in.Pinned != nil && *in.Pinned}
		return s.writeIssueFilter(ctx, in, http.MethodPost, base, body, "Guardado el filtro:")
	}
	id := strings.TrimSpace(in.ID)
	if id == "" || id == "." || id == ".." {
		return "", errors.New("«id» es el del filtro, el que da issue_filters sin action")
	}
	path := base + "/" + url.PathEscape(id)
	switch in.Action {
	case "run":
		all, _, err := allPages[savedIssueFilter](ctx, s, base)
		if err != nil {
			return "", err
		}
		f, err := findFilter(all, id)
		if err != nil {
			return "", err
		}
		return s.listIssues(ctx, listIssuesInput{Project: in.Project, Query: f.Query, cursorInput: cursorInput{Cursor: in.Cursor}, textInput: in.textInput})
	case "edit":
		body := map[string]any{}
		if in.Name != nil {
			body["name"] = *in.Name
		}
		if in.Query != nil {
			body["query"] = *in.Query
		}
		if in.Pinned != nil {
			body["pinned"] = *in.Pinned
		}
		if len(body) == 0 {
			return "", errors.New("di qué cambia: name, query o pinned")
		}
		return s.writeIssueFilter(ctx, in, http.MethodPatch, path, body, "Cambiado el filtro:")
	case "delete":
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return "Filtro borrado.", nil
	case "alert":
		if in.Alert == nil {
			return "", errors.New("di alert: true o false")
		}
		method, said := http.MethodPut, "Aviso encendido."
		if !*in.Alert {
			method, said = http.MethodDelete, "Aviso apagado."
		}
		if err := s.call(ctx, method, path+"/alert", nil, nil); err != nil {
			return "", err
		}
		return said, nil
	}
	return "", errors.New("«action» es list, create, edit, delete, alert o run")
}

// issueViews son las búsquedas guardadas de la cuenta, sin proyecto (/api/v1/user/issue-views): no se comparten ni avisan.
func (s *session) issueViews(ctx context.Context, in issueFiltersInput) (string, error) {
	const base = "/api/v1/user/issue-views"
	if in.Action == "alert" || in.Shared || in.Pinned != nil {
		return "", errors.New("sin project son tus búsquedas guardadas: no se comparten, no se fijan y no avisan")
	}
	body := map[string]any{}
	if in.Name != nil {
		body["name"] = *in.Name
	}
	if in.Query != nil {
		body["query"] = *in.Query
	}
	method, path, said := http.MethodPost, base, "Guardada la búsqueda:"
	switch in.Action {
	case "", "list":
		var d struct {
			Views []savedIssueFilter `json:"views"`
		}
		if err := s.get(ctx, base, &d); err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		if len(d.Views) == 0 {
			t.line("No tienes búsquedas de issues guardadas.")
			return t.finish(), nil
		}
		t.line("Tus búsquedas de issues (action=run con su id las corre):")
		t.open()
		for _, f := range d.Views {
			t.issueFilter(f)
		}
		t.close()
		return t.finish(), nil
	case "create":
		if in.Name == nil || in.Query == nil {
			return "", errors.New("para crear hacen falta name y query")
		}
	case "run":
		var d struct {
			Views []savedIssueFilter `json:"views"`
		}
		if err := s.get(ctx, base, &d); err != nil {
			return "", err
		}
		f, err := findFilter(d.Views, strings.TrimSpace(in.ID))
		if err != nil {
			return "", err
		}
		return s.runIssueView(ctx, in, f.Query)
	case "edit", "delete":
		id := strings.TrimSpace(in.ID)
		if id == "" || id == "." || id == ".." {
			return "", errors.New("«id» es el de la búsqueda, el que da issue_filters sin action")
		}
		path = base + "/" + url.PathEscape(id)
		if in.Action == "delete" {
			if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
				return "", err
			}
			return "Búsqueda borrada.", nil
		}
		if len(body) == 0 {
			return "", errors.New("di qué cambia: name o query")
		}
		method, said = http.MethodPatch, "Cambiada la búsqueda:"
	default:
		return "", errors.New("«action» es list, create, edit, delete o run")
	}
	return s.writeIssueFilter(ctx, in, method, path, body, said)
}

// findFilter busca por id en lo que se acaba de listar.
func findFilter(list []savedIssueFilter, id string) (savedIssueFilter, error) {
	for _, f := range list {
		if strings.EqualFold(f.ID, id) {
			return f, nil
		}
	}
	return savedIssueFilter{}, errors.New("no hay una búsqueda con ese «id»: issue_filters sin action da las que ves")
}

// runIssueView corre una búsqueda de la cuenta sobre todos los proyectos (GET /api/v1/issues, la sintaxis con la que se guardó;
// search_issues es otra búsqueda y no entiende todos sus filtros).
func (s *session) runIssueView(ctx context.Context, in issueFiltersInput, query string) (string, error) {
	var d page[issue]
	path := "/api/v1/issues?" + url.Values{"q": {query}, "limit": {"30"}}.Encode()
	if err := s.get(ctx, withCursor(path, in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Nada cumple esa búsqueda.")
		return t.finish(), nil
	}
	t.open()
	for _, i := range d.Data {
		t.line("- %s/%s#%d %s · %s (de %s)", i.Org, i.Project, i.Number, t.inline(i.Title, 150), estadoEnClaro(i.State, i.Status), t.who(i.Author))
	}
	t.close()
	t.moreAfter(d.Next)
	return t.finish(), nil
}

func (s *session) writeIssueFilter(ctx context.Context, in issueFiltersInput, method, path string, body any, said string) (string, error) {
	var f savedIssueFilter
	if err := s.call(ctx, method, path, body, &f); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("%s", said)
	t.open()
	t.issueFilter(f)
	t.close()
	if method == http.MethodPost {
		t.line("Para deshacerlo: issue_filters con action=delete y id=%s.", t.inline(f.ID, 40))
	}
	return t.finish(), nil
}
