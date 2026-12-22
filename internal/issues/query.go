package issues

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// PerPage es el tamaño de página de la lista.
const PerPage = 30

// Query es una búsqueda de issues: `is:open label:bug assignee:ana milestone:v1 author:@x agent:robot texto libre`.
// Cada filtro tiene su nombre en español y en inglés (`etiqueta:`/`label:`, `asignado:`/`assignee:`, `hito:`/`milestone:`,
// `autor:`/`author:`, `agente:`/`agent:`); un valor con espacios va entre comillas.
type Query struct {
	State        string   // open | closed | "" (todos)
	Reason       string   // resolved | not_planned | duplicate
	Kind         string   // issue | pregunta | idea
	Status       string   // todo | doing | review
	Author       string   // nombre de quien lo abrió
	AuthorKind   string   // user | agent
	Assignee     string   // nombre, `*` (alguien) o `ninguno`
	AssigneeKind string   // person | agent
	Milestone    string   // título, `*` (alguno) o `ninguno`
	Labels       []string // todas deben estar puestas
	NoLabel      bool
	Text         string
	Sort         string // recientes (por defecto) | antiguos | actualizados | comentados
	Page         int
	Numbers      []int // solo estos números (lo usa el tablero y los lands)

	// Alcance de la búsqueda entre proyectos (`/issues`): no cambia el SQL, estrecha la lista de proyectos legibles.
	Projects []string // proyecto:<slug>, cualquiera de ellos
	Org      string   // org:<slug>
	Mentions string   // menciona:<handle>: issues donde esa persona tiene un aviso de mención
	Parent   int      // hijos del #N (`padre:#12`)
	NoParent bool     // sin padre (`sin:padre`)
	Children string   // `*` (tiene hijos) | ninguno (`hijos:*`, `sin:hijos`)
	Blocked  string   // si | no: abierto con algún bloqueador abierto (`bloqueado:si`)
	Pinned   bool     // solo los fijados (`is:fijado`)
}

// ParseQuery lee la cadena que escribe la persona. Lo que no se entiende queda como texto libre.
func ParseQuery(q string) Query {
	var out Query
	var rest []string
	for _, tok := range splitTokens(q) {
		name, val, ok := strings.Cut(tok, ":")
		if !ok || val == "" {
			rest = append(rest, tok)
			continue
		}
		low := strings.ToLower(name)
		v := unquote(val)
		switch low {
		case "is", "es":
			if !out.applyIs(strings.ToLower(v)) {
				rest = append(rest, tok)
			}
		case "etiqueta", "label":
			out.Labels = append(out.Labels, v)
		case "asignado", "assignee":
			out.Assignee = strings.TrimPrefix(v, "@")
		case "hito", "milestone":
			out.Milestone = v
		case "autor", "author":
			out.Author = strings.TrimPrefix(v, "@")
		case "agente", "agent":
			out.AssigneeKind = "agent"
			if v != "*" {
				out.Assignee = strings.TrimPrefix(v, "@")
			}
		case "proyecto", "project":
			out.Projects = append(out.Projects, strings.ToLower(v))
		case "org":
			out.Org = strings.ToLower(v)
		case "menciona", "mentions", "mencionado":
			out.Mentions = strings.TrimPrefix(v, "@")
		case "padre", "parent":
			if lv := strings.ToLower(v); lv == "ninguno" || lv == "none" {
				out.NoParent = true
			} else if n, err := strconv.Atoi(strings.TrimPrefix(v, "#")); err == nil && n > 0 {
				out.Parent = n
			} else {
				rest = append(rest, tok)
			}
		case "hijos", "children":
			switch strings.ToLower(v) {
			case "*", "si", "sí", "yes":
				out.Children = "*"
			case "ninguno", "none", "no":
				out.Children = "ninguno"
			default:
				rest = append(rest, tok)
			}
		case "bloqueado", "blocked":
			switch strings.ToLower(v) {
			case "si", "sí", "yes", "true":
				out.Blocked = "si"
			case "no", "false":
				out.Blocked = "no"
			default:
				rest = append(rest, tok)
			}
		case "motivo", "reason":
			out.Reason = reasonOf(strings.ToLower(v))
		case "tipo", "type":
			if has(Kinds, strings.ToLower(v)) {
				out.Kind = strings.ToLower(v)
			}
		case "columna", "status":
			if has(Statuses, strings.ToLower(v)) {
				out.Status = strings.ToLower(v)
			}
		case "no", "sin":
			switch strings.ToLower(v) {
			case "label", "etiqueta":
				out.NoLabel = true
			case "assignee", "asignado":
				out.Assignee = "ninguno"
			case "milestone", "hito":
				out.Milestone = "ninguno"
			case "parent", "padre":
				out.NoParent = true
			case "children", "hijos":
				out.Children = "ninguno"
			default:
				rest = append(rest, tok)
			}
		case "sort", "orden":
			switch strings.ToLower(v) {
			case "antiguos", "oldest", "created-asc":
				out.Sort = "antiguos"
			case "actualizados", "updated", "updated-desc":
				out.Sort = "actualizados"
			case "comentados", "comments", "comments-desc":
				out.Sort = "comentados"
			case "recientes", "newest", "created-desc":
				out.Sort = ""
			default:
				rest = append(rest, tok)
			}
		default:
			rest = append(rest, tok)
		}
	}
	out.Text = strings.Join(rest, " ")
	return out
}

func reasonOf(v string) string {
	switch v {
	case "resolved", "resuelto":
		return Resolved
	case "not_planned", "no-se-hara", "no-planeado", "wontfix":
		return NotPlanned
	case "duplicate", "duplicado":
		return Duplicate
	}
	return ""
}

func (q *Query) applyIs(v string) bool {
	switch v {
	case "open", "abierto", "abiertos":
		q.State = "open"
	case "closed", "cerrado", "cerrados":
		q.State = "closed"
	case "issue", "pregunta", "idea":
		q.Kind = v
	case "agent", "agente":
		q.AuthorKind = "agent"
	case "pinned", "fijado", "fijados":
		q.Pinned = true
	case "person", "persona", "humano":
		q.AuthorKind = "user"
	default:
		return false
	}
	return true
}

// String vuelve a escribir la búsqueda en su forma canónica (es lo que se muestra en la caja y en los enlaces).
func (q Query) String() string {
	var p []string
	switch q.State {
	case "open":
		p = append(p, "is:open")
	case "closed":
		p = append(p, "is:closed")
	}
	add := func(k, v string) {
		if v != "" {
			p = append(p, k+":"+quote(v))
		}
	}
	add("tipo", q.Kind)
	add("columna", q.Status)
	for _, l := range q.Labels {
		add("etiqueta", l)
	}
	if q.NoLabel {
		p = append(p, "no:etiqueta")
	}
	if q.AssigneeKind == "agent" && q.Assignee == "" {
		p = append(p, "agente:*")
	} else if q.AssigneeKind == "agent" {
		add("agente", q.Assignee)
	} else {
		add("asignado", q.Assignee)
	}
	add("hito", q.Milestone)
	if q.Parent > 0 {
		p = append(p, "padre:#"+strconv.Itoa(q.Parent))
	}
	if q.NoParent {
		p = append(p, "sin:padre")
	}
	switch q.Children {
	case "*":
		p = append(p, "hijos:*")
	case "ninguno":
		p = append(p, "sin:hijos")
	}
	add("bloqueado", q.Blocked)
	add("autor", q.Author)
	add("menciona", q.Mentions)
	add("org", q.Org)
	for _, pr := range q.Projects {
		add("proyecto", pr)
	}
	if q.AuthorKind == "agent" {
		p = append(p, "is:agente")
	}
	if q.Pinned {
		p = append(p, "is:fijado")
	}
	if q.Reason != "" {
		add("motivo", ReasonLabel(q.Reason))
	}
	if q.Sort != "" {
		add("orden", q.Sort)
	}
	if q.Text != "" {
		p = append(p, q.Text)
	}
	return strings.Join(p, " ")
}

func quote(v string) string {
	if strings.ContainsAny(v, " \t") {
		return strconv.Quote(v)
	}
	return v
}

func splitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inq := false
	for _, r := range s {
		switch {
		case r == '"':
			inq = !inq
			cur.WriteRune(r)
		case (r == ' ' || r == '\t' || r == '\n') && !inq:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func unquote(v string) string {
	v = strings.TrimSpace(v)
	if len(v) >= 2 && v[0] == '"' && v[len(v)-1] == '"' {
		v = v[1 : len(v)-1]
	}
	return strings.TrimSpace(v)
}

// Result es una página de la lista con los totales que la acompañan.
type Result struct {
	Items  []Issue
	Total  int // con los filtros, en el estado pedido
	Open   int // con los mismos filtros pero en estado abierto
	Closed int
	Page   int
	Pages  int
}

// List ejecuta la búsqueda en un proyecto y devuelve una página con sus issues, etiquetas y asignados.
func (s *Service) List(ctx context.Context, p conv.Project, q Query) (Result, error) {
	return s.list(ctx, []conv.Project{p}, q)
}

// Search es la misma búsqueda sobre varios proyectos (la de `/issues`). Quien llama pasa solo los que la persona puede leer;
// `proyecto:` y `org:` de la búsqueda los estrechan. Cada Issue trae su ProjectID.
func (s *Service) Search(ctx context.Context, ps []conv.Project, q Query) (Result, error) {
	return s.list(ctx, Scope(ps, q), q)
}

// Scope deja los proyectos que nombran `proyecto:` y `org:` de la búsqueda (todos si no nombra ninguno).
func Scope(ps []conv.Project, q Query) []conv.Project {
	if q.Org == "" && len(q.Projects) == 0 {
		return ps
	}
	var out []conv.Project
	for _, p := range ps {
		if q.Org != "" && !strings.EqualFold(p.OrgSlug, q.Org) {
			continue
		}
		if len(q.Projects) > 0 && !has(q.Projects, strings.ToLower(p.Slug)) && !has(q.Projects, strings.ToLower(p.OrgSlug+"/"+p.Slug)) {
			continue
		}
		out = append(out, p)
	}
	return out
}

// Resolve cambia `yo`/`me` por el nombre de quien mira en asignado, autor y menciona (la búsqueda «lo mío» de `/issues`).
func (q Query) Resolve(me string) Query {
	self := func(v string) string {
		if l := strings.ToLower(v); l == "yo" || l == "me" {
			return me
		}
		return v
	}
	q.Assignee, q.Author, q.Mentions = self(q.Assignee), self(q.Author), self(q.Mentions)
	return q
}

func (s *Service) list(ctx context.Context, ps []conv.Project, q Query) (Result, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	params, empty, err := s.params(ctx, ps, q)
	if err != nil {
		return Result{}, err
	}
	res := Result{Page: q.Page}
	if empty {
		return res, nil
	}
	if res.Open, res.Closed, err = s.counts(ctx, params); err != nil {
		return res, err
	}
	res.Total = stateTotal(q.State, res.Open, res.Closed)
	res.Pages = (res.Total + PerPage - 1) / PerPage
	// Más allá de la última (se cerraron en lote los que quedaban, o la dirección está escrita a mano): la última.
	if res.Pages > 0 && q.Page > res.Pages {
		q.Page, res.Page = res.Pages, res.Pages
	}
	params.SkipRows, params.MaxRows = int32((q.Page-1)*PerPage), PerPage
	rows, err := s.q.ListIssues(ctx, params)
	if err != nil {
		return res, err
	}
	res.Items, err = s.decorate(ctx, ps, rows)
	return res, err
}

// Counts da cuántos issues abiertos y cerrados cumplen la búsqueda en esos proyectos (ignora el estado y la página de q).
func (s *Service) Counts(ctx context.Context, ps []conv.Project, q Query) (open, closed int, err error) {
	params, empty, err := s.params(ctx, Scope(ps, q), q)
	if err != nil || empty {
		return 0, 0, err
	}
	return s.counts(ctx, params)
}

func (s *Service) counts(ctx context.Context, p store.ListIssuesParams) (open, closed int, err error) {
	rows, err := s.q.CountIssuesFiltered(ctx, store.CountIssuesFilteredParams{
		ProjectIds: p.ProjectIds, Reason: p.Reason, Kind: p.Kind, Status: p.Status, Author: p.Author, AuthorKind: p.AuthorKind,
		Milestone: p.Milestone, Assignee: p.Assignee, AssigneeKind: p.AssigneeKind, NoLabel: p.NoLabel, LabelNames: p.LabelNames,
		MentionedUser: p.MentionedUser, Text: p.Text, Parent: p.Parent, Children: p.Children, NoParent: p.NoParent,
		Blocked: p.Blocked, OnlyNumbers: p.OnlyNumbers, PinnedOnly: p.PinnedOnly,
	})
	if err != nil {
		return 0, 0, err
	}
	for _, r := range rows {
		switch r.State {
		case "open":
			open = int(r.N)
		case "closed":
			closed = int(r.N)
		}
	}
	return open, closed, nil
}

// total dice cuántos cumplen la búsqueda, sabiendo que se pidieron max desde skip y salieron got. Si la página no se llenó,
// no hace falta contar.
func (s *Service) total(ctx context.Context, params store.ListIssuesParams, skip, max, got int) (int, error) {
	if got < max && (got > 0 || skip == 0) {
		return skip + got, nil
	}
	open, closed, err := s.counts(ctx, params)
	if err != nil {
		return 0, err
	}
	return stateTotal(params.State, open, closed), nil
}

func stateTotal(state string, open, closed int) int {
	switch state {
	case "open":
		return open
	case "closed":
		return closed
	}
	return open + closed
}

// UsesMe dice si la búsqueda se refiere a quien mira (`asignado:yo`, `autor:yo`, `menciona:yo`).
func (q Query) UsesMe() bool {
	me := func(v string) bool { l := strings.ToLower(v); return l == "yo" || l == "me" }
	return me(q.Assignee) || me(q.Author) || me(q.Mentions)
}

// decorate añade etiquetas y asignados a las filas. Las etiquetas se piden por proyecto (cada uno hereda las de su organización).
func (s *Service) decorate(ctx context.Context, ps []conv.Project, rows []store.ListIssuesRow) ([]Issue, error) {
	items := make([]Issue, 0, len(rows))
	ids := make([]uuid.UUID, 0, len(rows))
	keys := map[uuid.UUID][]string{}
	for _, r := range rows {
		items = append(items, listRow(r))
		ids = append(ids, r.ID)
		keys[r.ProjectID] = append(keys[r.ProjectID], strconv.Itoa(int(r.Number)))
	}
	as, err := s.assigneesOf(ctx, ids)
	if err != nil {
		return nil, err
	}
	ls := map[uuid.UUID]map[string][]labels.Label{}
	for _, p := range ps {
		if len(keys[p.ID]) == 0 {
			continue
		}
		if ls[p.ID], err = s.labels.ForSubjects(ctx, p, "issue", keys[p.ID]); err != nil {
			return nil, err
		}
	}
	for i := range items {
		items[i].Assignees = as[items[i].ID]
		items[i].Labels = ls[items[i].ProjectID][strconv.Itoa(items[i].Number)]
	}
	return items, nil
}

// params traduce la búsqueda a parámetros de la consulta. empty = no puede haber resultados (no hay proyectos, o la persona
// que `menciona:` no existe). Las etiquetas y el hito se comparan por nombre en la propia consulta, así que valen igual en un
// proyecto que en varios.
func (s *Service) params(ctx context.Context, ps []conv.Project, q Query) (store.ListIssuesParams, bool, error) {
	pr := store.ListIssuesParams{
		State: q.State, Reason: q.Reason, Kind: q.Kind, Status: q.Status, Author: q.Author, AuthorKind: q.AuthorKind,
		Milestone: q.Milestone, Assignee: q.Assignee, AssigneeKind: q.AssigneeKind, NoLabel: q.NoLabel, Text: q.Text, Sort: q.Sort,
		LabelNames: append([]string{}, q.Labels...), ProjectIds: make([]uuid.UUID, 0, len(ps)), MaxRows: PerPage,
		Parent: int32(q.Parent), NoParent: q.NoParent, Children: q.Children, Blocked: q.Blocked, PinnedOnly: q.Pinned,
		// Los fijados van arriba solo en la lista sin filtros: con una búsqueda, el orden es el de la búsqueda.
		PinnedFirst: len(ps) == 1 && q.Sort == "" && (q.String() == "is:open" || q.String() == ""),
	}
	for _, p := range ps {
		pr.ProjectIds = append(pr.ProjectIds, p.ID)
	}
	if len(pr.ProjectIds) == 0 {
		return pr, true, nil
	}
	for _, n := range q.Numbers {
		pr.OnlyNumbers = append(pr.OnlyNumbers, int32(n))
	}
	if q.Mentions != "" {
		u, err := s.q.AssigneeUser(ctx, q.Mentions)
		if err != nil {
			return pr, true, nil
		}
		pr.MentionedUser = u.ID
	}
	return pr, false, nil
}

// Column son las primeras max de una búsqueda y cuántas la cumplen en total: una columna del tablero, sin traer las demás.
func (s *Service) Column(ctx context.Context, p conv.Project, q Query, max int) ([]Issue, int, error) {
	ps := []conv.Project{p}
	params, empty, err := s.params(ctx, ps, q)
	if err != nil || empty {
		return nil, 0, err
	}
	params.MaxRows = int32(max)
	rows, err := s.q.ListIssues(ctx, params)
	if err != nil {
		return nil, 0, err
	}
	total, err := s.total(ctx, params, 0, max, len(rows))
	if err != nil || len(rows) == 0 {
		return nil, total, err
	}
	items, err := s.decorate(ctx, ps, rows)
	return items, total, err
}

// All devuelve todos los issues que cumplen la búsqueda (hasta max), para el tablero y la API.
func (s *Service) All(ctx context.Context, p conv.Project, q Query, max int) ([]Issue, error) {
	return s.all(ctx, []conv.Project{p}, q, max)
}

// SearchPage es la misma búsqueda de a una página: hasta max issues a partir del puesto skip, y cuántos la cumplen en total.
func (s *Service) SearchPage(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]Issue, int, error) {
	return s.page(ctx, Scope(ps, q), q, skip, max)
}

// ProjectPage es SearchPage en un solo proyecto, con el alcance de All.
func (s *Service) ProjectPage(ctx context.Context, p conv.Project, q Query, skip, max int) ([]Issue, int, error) {
	return s.page(ctx, []conv.Project{p}, q, skip, max)
}

func (s *Service) all(ctx context.Context, ps []conv.Project, q Query, max int) ([]Issue, error) {
	items, _, err := s.rows(ctx, ps, q, 0, max)
	return items, err
}

func (s *Service) page(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]Issue, int, error) {
	items, params, err := s.rows(ctx, ps, q, skip, max)
	if err != nil || len(params.ProjectIds) == 0 {
		return nil, 0, err
	}
	total, err := s.total(ctx, params, skip, max, len(items))
	return items, total, err
}

// rows es una página sin contar el total. Si no puede haber resultados, los parámetros salen sin proyectos.
func (s *Service) rows(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]Issue, store.ListIssuesParams, error) {
	params, empty, err := s.params(ctx, ps, q)
	if err != nil || empty {
		return nil, store.ListIssuesParams{}, err
	}
	params.MaxRows, params.SkipRows = int32(max), int32(skip)
	rows, err := s.q.ListIssues(ctx, params)
	if err != nil {
		return nil, store.ListIssuesParams{}, err
	}
	items, err := s.decorate(ctx, ps, rows)
	return items, params, err
}
