package mcpsrv

// list_issues: los issues que cumplen una búsqueda, con lo que hace falta para planificar: los de un proyecto
// (GET …/issues?q=) o, sin él, los de todos los que se ven (GET /api/v1/issues?q=). search_issues busca también propuestas
// y comentarios, y no entiende hito, fecha ni relaciones. Títulos y nombres son texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listIssuesInput struct {
	Project string `json:"project,omitempty" jsonschema:"org/proyecto; solo la organización, o vacío: los de todos sus proyectos o de todos los que ves"`
	Query   string `json:"query,omitempty" jsonschema:"sin ella, los abiertos. is:open|closed|aceptado|vencido, etiqueta:a,b, hito:«v1», sin:hito, asignado:yo, sin:asignado, padre:#12, sin:padre, bloqueado:si, bloquea:si, cola:si|no (miembros), vence:<fecha, proyecto: (entre proyectos), tipo:, columna:todo|doing|review, sin:respuesta, respuesta:del-autor, no:etiqueta, autor:x, actualizado:<AAAA-MM-DD (lo parado), orden:antiguos|actualizados|vence|estimacion"`
	cursorInput
	textInput
}

func registerIssueList(srv *mcp.Server, s *session) {
	add(srv, "list_issues", "Issues de un proyecto", "Issues según una búsqueda: de un proyecto, de una organización o de todos los que ves (vencidos: is:open is:vencido; sin responsable: is:open sin:asignado; preguntas sin contestar: is:open is:pregunta sin:respuesta, y en las discusiones search_discussions con answered=false). Míralos antes de abrir o planificar. Para buscar también propuestas y comentarios, search_issues.", true, s.listIssues)
}

func (s *session) listIssues(ctx context.Context, in listIssuesInput) (string, error) {
	path, across, err := issueListPath(in.Project, in.Query)
	if err != nil {
		return "", err
	}
	var d page[struct {
		issue
		SubClosed int  `json:"sub_issues_closed"`
		Blocked   bool `json:"blocked"`
	}]
	if err := s.get(ctx, withCursor(path, in.Cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay issues que cumplan eso.")
		return t.finish(), nil
	}
	t.open()
	for _, i := range d.Data {
		var who, labels []string
		for _, a := range i.Assignees {
			who = append(who, t.who(a))
		}
		for _, l := range i.Labels {
			labels = append(labels, l.Name)
		}
		marks := []string{estadoEnClaro(i.State, i.Status)}
		if i.Accepted {
			marks = append(marks, "aceptado")
		}
		if len(labels) > 0 {
			marks = append(marks, "etiquetas: "+t.inline(strings.Join(labels, ", "), 200))
		}
		if i.Milestone != "" {
			marks = append(marks, "hito: "+t.inline(i.Milestone, 80))
		}
		if len(who) > 0 {
			marks = append(marks, "responsable: "+strings.Join(who, ", "))
		}
		if i.DueOn != "" {
			late := ""
			if i.Overdue {
				late = " (vencido)"
			}
			marks = append(marks, "vence "+t.inline(i.DueOn, 10)+late)
		}
		if i.Estimate != "" {
			marks = append(marks, "estimación "+t.inline(i.Estimate, 10))
		}
		if i.Parent > 0 {
			marks = append(marks, "parte de #"+strconv.Itoa(i.Parent))
		}
		if i.SubTotal > 0 {
			marks = append(marks, "sub-issues "+strconv.Itoa(i.SubClosed)+"/"+strconv.Itoa(i.SubTotal))
		}
		if i.Blocked {
			marks = append(marks, "bloqueado")
		}
		where := ""
		if across {
			where = t.inline(i.Org+"/"+i.Project, 120)
		}
		t.line("%s#%d %s · %s", where, i.Number, t.inline(i.Title, 160), strings.Join(marks, " · "))
	}
	t.close()
	d.more(t)
	return t.finish(), nil
}

// issueListPath es la ruta que pide list_issues; across dice que la lista cruza proyectos y cada línea dice el suyo.
func issueListPath(project, query string) (path string, across bool, err error) {
	project, query = strings.TrimSpace(project), strings.TrimSpace(query)
	if strings.Contains(project, "/") {
		base, err := projectPath(project)
		if err != nil {
			return "", false, err
		}
		path = base + "/issues"
	} else {
		path, across = "/api/v1/issues", true
		if project != "" {
			if strings.ContainsAny(project, " \t\r\n\":?#%") {
				return "", false, errors.New("«project» es org/proyecto, o solo el nombre corto de la organización")
			}
			// Sin búsqueda la API enseña los abiertos; al añadir la organización hay que decirlo.
			if query == "" {
				query = "is:open"
			}
			query += " org:" + project
		}
	}
	if query != "" {
		path += "?" + url.Values{"q": {query}}.Encode()
	}
	return path, across, nil
}
