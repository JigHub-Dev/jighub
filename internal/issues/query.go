package issues

import (
	"context"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/antes"
	"jighub/internal/conv"
	"jighub/internal/db"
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
	TypeName     string   // tipo de issue de la organización (tipos.go), o `ninguno`
	Status       string   // todo | doing | review
	Author       string   // nombre de quien lo abrió
	AuthorKind   string   // user | agent
	Assignee     string   // nombre, `*` (alguien) o `ninguno`
	AssigneeKind string   // person | agent
	Milestone    string   // título, `*` (alguno) o `ninguno`
	Labels       []string // todas deben estar puestas
	NotLabels    []string // ninguna puede estarlo (`-etiqueta:`)
	Commenter    string   // comenta:<nombre>: tiene un comentario suyo
	Involves     string   // participa:<nombre>: lo abrió, lo tiene asignado, comentó o la mencionaron
	NoLabel      bool
	Text         string
	Sort         string    // recientes (por defecto) | antiguos | actualizados | comentados | estimacion (de mayor a menor) | vence (lo antes primero)
	Estimate     []string  // `estimacion:3`, `estimacion:M`, `estimacion:>3`, `estimacion:2..8`: se cumplen a la vez
	Estimated    string    // `*` (con estimación) | ninguna (`sin:estimacion`)
	Due          DateRange // `vence:2026-01-31`, `vence:<2026-02-01`, `vence:a..b`: la fecha límite
	Dated        string    // `*` (`vence:*`, con fecha límite) | ninguno (`sin:vencimiento`)
	Overdue      bool      // `is:vencido`: abierto y pasada su fecha límite
	Page         int
	Numbers      []int // solo estos números (lo usa el tablero y los lands)

	// Varios valores, negaciones y fechas (docs/diseno/CALIFICADORES-DE-BUSQUEDA.md, calificadores.go).
	AnyLabels     []string // cada elemento son nombres separados por coma, y basta una puesta (`etiqueta:a,b`)
	Authors       []string // `autor:a,b`: cualquiera de ellos. Con uno solo va en Author
	Assignees     []string // `asignado:a,b`. Con uno solo va en Assignee
	NotAuthors    []string // `-autor:`
	NotAssignees  []string // `-asignado:`
	NotMilestones []string // `-hito:`
	Created       DateRange
	Updated       DateRange
	Closed        DateRange
	TooBig        bool // algún calificador pide más de MaxValues: no se busca nada

	// Alcance de la búsqueda entre proyectos (`/issues`): no cambia el SQL, estrecha la lista de proyectos legibles.
	Projects []string // proyecto:<slug>, cualquiera de ellos
	Org      string   // org:<slug>
	Mentions string   // menciona:<handle>: issues donde esa persona tiene un aviso de mención
	Parent   int      // hijos del #N (`padre:#12`)
	NoParent bool     // sin padre (`sin:padre`)
	Children string   // `*` (tiene hijos) | ninguno | hechos (los tiene y todos cerrados) (`hijos:*`, `sin:hijos`, `hijos:hechos`)
	Blocked  string   // si | no: abierto con algún bloqueador abierto (`bloqueado:si`)
	Queued   string   // si | no: abierto y en la cola de agentes (`cola:si`); solo en los proyectos de los que se es miembro
	Pinned   bool     // solo los fijados (`is:fijado`)
	Blocks   string   // si | no: abierto y bloquea a algún abierto (`bloquea:si`)
	Response string   // ninguna (`sin:respuesta`: nadie más que quien lo abrió ha comentado) | del-autor (`respuesta:del-autor`)
	Accepted bool     // solo los que quien mantiene aceptó para contribuir (`is:aceptado`)
}

// Valores de `respuesta:`, para la cola de triaje.
const (
	NoResponse     = "ninguna"
	AuthorFollowUp = "del-autor" // otro contestó y quien lo abrió volvió a escribir: te toca
)

// Varios valores separados por coma (`etiqueta:a,b`), negaciones con `-` y fechas (`creado:>2026-01-01`) en calificadores.go.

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
			switch vs := splitList(val); len(vs) {
			case 0:
				rest = append(rest, tok)
			case 1:
				out.Labels = append(out.Labels, vs[0])
			default:
				out.AnyLabels = append(out.AnyLabels, strings.Join(vs, ","))
			}
		case "-etiqueta", "-label":
			if vs := splitList(val); len(vs) > 0 {
				out.NotLabels = append(out.NotLabels, vs...)
			} else {
				rest = append(rest, tok)
			}
		case "comenta", "comentó", "comento", "commenter":
			out.Commenter = strings.TrimPrefix(v, "@")
		case "participa", "involucra", "involves":
			out.Involves = strings.TrimPrefix(v, "@")
		case "asignado", "assignee":
			if !out.setAssignee(val) {
				rest = append(rest, tok)
			}
		case "hito", "milestone": // un título puede llevar comas: no se parte
			out.Milestone = v
		case "autor", "author":
			switch vs := names(val); len(vs) {
			case 0:
				rest = append(rest, tok)
			case 1:
				out.Author, out.Authors = vs[0], nil
			default:
				out.Author, out.Authors = "", vs
			}
		case "agente", "agent":
			out.AssigneeKind = "agent"
			if v != "*" && !out.setAssignee(val) {
				rest = append(rest, tok)
			}
		case "-autor", "-author":
			if vs := names(val); len(vs) > 0 {
				out.NotAuthors = append(out.NotAuthors, vs...)
			} else {
				rest = append(rest, tok)
			}
		case "-asignado", "-assignee":
			if vs := names(val); len(vs) > 0 {
				out.NotAssignees = append(out.NotAssignees, vs...)
			} else {
				rest = append(rest, tok)
			}
		case "-hito", "-milestone":
			out.NotMilestones = append(out.NotMilestones, v)
		case "creado", "created":
			if !out.Created.narrow(v) {
				rest = append(rest, tok)
			}
		case "actualizado", "updated":
			if !out.Updated.narrow(v) {
				rest = append(rest, tok)
			}
		case "cerrado", "closed":
			if !out.Closed.narrow(v) {
				rest = append(rest, tok)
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
			case "hechos", "cerrados", "done":
				out.Children = "hechos"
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
		case "cola", "queued":
			switch strings.ToLower(v) {
			case "si", "sí", "yes", "true":
				out.Queued = "si"
			case "no", "false":
				out.Queued = "no"
			default:
				rest = append(rest, tok)
			}
		case "bloquea", "blocking":
			switch strings.ToLower(v) {
			case "si", "sí", "yes", "true":
				out.Blocks = "si"
			case "no", "false":
				out.Blocks = "no"
			default:
				rest = append(rest, tok)
			}
		case "respuesta", "response":
			switch strings.ToLower(v) {
			case NoResponse, "ninguno", "none", "no":
				out.Response = NoResponse
			case AuthorFollowUp, "autor", "author":
				out.Response = AuthorFollowUp
			default:
				rest = append(rest, tok)
			}
		case "motivo", "reason":
			out.Reason = reasonOf(strings.ToLower(v))
		case "tipo", "type": // la clase (issue, pregunta, idea) o, si no es una de ellas, un tipo de la organización
			switch lv := strings.ToLower(v); {
			case has(Kinds, lv):
				out.Kind = lv
			case lv == NoType || lv == "none":
				out.TypeName = NoType
			default:
				out.TypeName = v
			}
		case "estimacion", "estimación", "estimate":
			switch lv := strings.ToLower(v); lv {
			case "*", "si", "sí", "yes":
				out.Estimated = "*"
			case NoEstimate, "ninguno", "none", "no":
				out.Estimated = NoEstimate
			default:
				if _, _, ok := estimateExpr(v); ok {
					out.Estimate = append(out.Estimate, v)
				} else {
					rest = append(rest, tok)
				}
			}
		case "vence", "due":
			switch lv := strings.ToLower(v); lv {
			case "*", "si", "sí", "yes":
				out.Dated = "*"
			case NoDue, "none", "no":
				out.Dated = NoDue
			default:
				if !out.Due.narrow(v) {
					rest = append(rest, tok)
				}
			}
		case "columna", "status":
			if has(Statuses, strings.ToLower(v)) {
				out.Status = strings.ToLower(v)
			}
		case "no", "sin":
			switch strings.ToLower(v) {
			case "label", "etiqueta":
				out.NoLabel = true
			case "assignee", "asignado", "responsable":
				out.Assignee, out.Assignees = "ninguno", nil
			case "milestone", "hito":
				out.Milestone = "ninguno"
			case "type", "tipo":
				out.TypeName = NoType
			case "estimate", "estimacion", "estimación":
				out.Estimated = NoEstimate
			case "due", "vence", "vencimiento":
				out.Dated = NoDue
			case "parent", "padre":
				out.NoParent = true
			case "cola", "queue":
				out.Queued = "no"
			case "children", "hijos":
				out.Children = "ninguno"
			case "response", "respuesta":
				out.Response = NoResponse
			default:
				rest = append(rest, tok)
			}
		case "sort", "orden":
			switch strings.ToLower(v) {
			case "antiguos", "oldest", "created-asc":
				out.Sort = "antiguos"
			case "actualizados", "actualizado", "updated", "updated-desc":
				out.Sort = "actualizados"
			case "comentados", "comentarios", "comments", "comments-desc":
				out.Sort = "comentados"
			case "estimacion", "estimación", "estimate":
				out.Sort = "estimacion"
			case "vence", "vencimiento", "due":
				out.Sort = "vence"
			case "recientes", "newest", "creado", "created", "created-desc":
				out.Sort = ""
			default:
				rest = append(rest, tok)
			}
		default:
			rest = append(rest, tok)
		}
	}
	out.Text = strings.Join(rest, " ")
	labelCount := len(out.Labels)
	for _, g := range out.AnyLabels {
		labelCount += strings.Count(g, ",") + 1
	}
	out.TooBig = max(labelCount, len(out.NotLabels), len(out.Authors), len(out.Assignees), len(out.NotAuthors),
		len(out.NotAssignees), len(out.NotMilestones)) > MaxValues
	return out
}

// setAssignee pone uno o varios asignados; el último `asignado:` manda. false = no había ningún nombre.
func (q *Query) setAssignee(raw string) bool {
	switch vs := names(raw); len(vs) {
	case 0:
		return false
	case 1:
		q.Assignee, q.Assignees = vs[0], nil
	default:
		q.Assignee, q.Assignees = "", vs
	}
	return true
}

func reasonOf(v string) string {
	switch v {
	case "resolved", "resuelto":
		return Resolved
	case "not_planned", "no-se-hara", "no-planeado", "wontfix", "no se hará", "no se hara": // "no se hará" es como lo escribe String()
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
	case "accepted", "aceptado", "aceptada", "aceptados", "aceptadas":
		q.Accepted = true
	case "vencido", "vencidos", "overdue":
		q.Overdue = true
	case "bloqueado", "bloqueados", "blocked": // lo mismo que bloqueado:si
		q.Blocked = "si"
	case "bloquea", "blocking":
		q.Blocks = "si"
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
	add("tipo", q.TypeName)
	add("columna", q.Status)
	switch q.Estimated {
	case "*":
		p = append(p, "estimacion:*")
	case NoEstimate:
		p = append(p, "sin:estimacion")
	}
	for _, e := range q.Estimate {
		add("estimacion", e)
	}
	switch q.Dated {
	case "*":
		p = append(p, "vence:*")
	case NoDue:
		p = append(p, "sin:vencimiento")
	}
	if v := q.Due.value(); v != "" {
		p = append(p, "vence:"+v)
	}
	if q.Overdue {
		p = append(p, "is:vencido")
	}
	for _, l := range q.Labels {
		add("etiqueta", l)
	}
	for _, g := range q.AnyLabels {
		p = append(p, "etiqueta:"+writeList(strings.Split(g, ",")))
	}
	if q.NoLabel {
		p = append(p, "no:etiqueta")
	}
	assignee := quote(q.Assignee)
	if len(q.Assignees) > 0 {
		assignee = writeList(q.Assignees)
	}
	switch {
	case q.AssigneeKind == "agent" && assignee == "":
		p = append(p, "agente:*")
	case q.AssigneeKind == "agent":
		p = append(p, "agente:"+assignee)
	case assignee != "":
		p = append(p, "asignado:"+assignee)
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
	case "hechos":
		p = append(p, "hijos:hechos")
	}
	add("bloqueado", q.Blocked)
	add("bloquea", q.Blocks)
	add("cola", q.Queued)
	switch q.Response {
	case NoResponse:
		p = append(p, "sin:respuesta")
	case AuthorFollowUp:
		p = append(p, "respuesta:"+AuthorFollowUp)
	}
	add("autor", q.Author)
	if len(q.Authors) > 0 {
		p = append(p, "autor:"+writeList(q.Authors))
	}
	for _, neg := range []struct {
		key string
		vs  []string
	}{{"-autor", q.NotAuthors}, {"-asignado", q.NotAssignees}, {"-hito", q.NotMilestones}} {
		for _, v := range neg.vs {
			add(neg.key, v)
		}
	}
	for _, d := range []struct {
		key string
		r   DateRange
	}{{"creado", q.Created}, {"actualizado", q.Updated}, {"cerrado", q.Closed}} {
		if v := d.r.value(); v != "" {
			p = append(p, d.key+":"+v)
		}
	}
	add("menciona", q.Mentions)
	for _, l := range q.NotLabels {
		add("-etiqueta", l)
	}
	add("comenta", q.Commenter)
	add("participa", q.Involves)
	add("org", q.Org)
	for _, pr := range q.Projects {
		add("proyecto", pr)
	}
	switch q.AuthorKind {
	case "agent":
		p = append(p, "is:agente")
	case "user":
		p = append(p, "is:persona")
	}
	if q.Pinned {
		p = append(p, "is:fijado")
	}
	if q.Accepted {
		p = append(p, "is:aceptado")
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
	if strings.ContainsAny(v, " \t,") { // la coma separa valores: entre comillas es parte del nombre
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

// SearchRows es una tanda de Search sin contar: hasta max issues a partir del puesto skip. Para quien cuenta aparte, con Counts:
// contar recorre todo lo que cumple la búsqueda y leer una tanda, no.
func (s *Service) SearchRows(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]Issue, error) {
	items, _, err := s.rows(ctx, Scope(ps, q), q, skip, max)
	return items, err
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

// CurrentNames pone en los filtros que nombran a alguien (autor, asignado, menciona, comenta, participa) el nombre que su
// cuenta tiene hoy: una búsqueda o una vista guardada con el de antes no se queda vacía. q es una copia, y sus listas también.
func CurrentNames(ctx context.Context, qr store.Querier, q Query) Query {
	if q.TooBig {
		return q
	}
	now := func(v string) string { return antes.Now(ctx, qr, v) }
	q.Author, q.Assignee, q.Mentions = now(q.Author), now(q.Assignee), now(q.Mentions)
	q.Commenter, q.Involves = now(q.Commenter), now(q.Involves)
	all := func(vs []string) []string {
		var out []string
		for _, v := range vs {
			out = append(out, now(v))
		}
		return out
	}
	q.Authors, q.Assignees = all(q.Authors), all(q.Assignees)
	q.NotAuthors, q.NotAssignees = all(q.NotAuthors), all(q.NotAssignees)
	return q
}

// Resolve cambia `yo`/`me` por el nombre de quien mira donde se nombra a alguien (la búsqueda «lo mío» de `/issues`).
func (q Query) Resolve(me string) Query {
	self := func(v string) string {
		if l := strings.ToLower(v); l == "yo" || l == "me" {
			return me
		}
		return v
	}
	q.Assignee, q.Author, q.Mentions = self(q.Assignee), self(q.Author), self(q.Mentions)
	q.Commenter, q.Involves = self(q.Commenter), self(q.Involves)
	all := func(vs []string) []string { // copia: q es una copia, pero sus listas no
		var out []string
		for _, v := range vs {
			out = append(out, self(v))
		}
		return out
	}
	q.Authors, q.Assignees = all(q.Authors), all(q.Assignees)
	q.NotAuthors, q.NotAssignees = all(q.NotAuthors), all(q.NotAssignees)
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
		ProjectIds: p.ProjectIds, Reason: p.Reason, Kind: p.Kind, TypeName: p.TypeName, Status: p.Status, Author: p.Author, AuthorKind: p.AuthorKind,
		Milestone: p.Milestone, Assignee: p.Assignee, AssigneeKind: p.AssigneeKind, NoLabel: p.NoLabel, LabelNames: p.LabelNames,
		NotLabels: p.NotLabels, Commenter: p.Commenter, Involves: p.Involves, InvolvesUser: p.InvolvesUser,
		MentionedUser: p.MentionedUser, TextMatches: p.TextMatches, Parent: p.Parent, Children: p.Children, NoParent: p.NoParent,
		Blocked: p.Blocked, Blocks: p.Blocks, OnlyNumbers: p.OnlyNumbers, PinnedOnly: p.PinnedOnly, Response: p.Response, AcceptedOnly: p.AcceptedOnly,
		Estimated: p.Estimated, EstimateMin: p.EstimateMin, EstimateMax: p.EstimateMax,
		Dated: p.Dated, Overdue: p.Overdue, DueFrom: p.DueFrom, DueTo: p.DueTo,
		AnyLabels: p.AnyLabels, AnyAuthors: p.AnyAuthors, NotAuthors: p.NotAuthors, AnyAssignees: p.AnyAssignees,
		NotAssignees: p.NotAssignees, NotMilestones: p.NotMilestones, CreatedFrom: p.CreatedFrom, CreatedTo: p.CreatedTo,
		UpdatedFrom: p.UpdatedFrom, UpdatedTo: p.UpdatedTo, ClosedFrom: p.ClosedFrom, ClosedTo: p.ClosedTo,
		CrossReadable: p.CrossReadable, Queued: p.Queued, QueueProjects: p.QueueProjects,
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

// UsesMe dice si la búsqueda se refiere a quien mira (`asignado:yo`, `-autor:yo`, `menciona:yo`, `participa:yo`…).
func (q Query) UsesMe() bool {
	me := func(v string) bool { l := strings.ToLower(v); return l == "yo" || l == "me" }
	return me(q.Assignee) || me(q.Author) || me(q.Mentions) || me(q.Commenter) || me(q.Involves) ||
		slices.ContainsFunc(q.Authors, me) || slices.ContainsFunc(q.Assignees, me) ||
		slices.ContainsFunc(q.NotAuthors, me) || slices.ContainsFunc(q.NotAssignees, me)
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
	refs := make([]*Issue, len(items))
	for i := range items {
		refs[i] = &items[i]
	}
	// Cada dato se lee aparte y escribe en sus propios campos: van juntos.
	var as map[uuid.UUID][]Assignee
	ls := map[uuid.UUID]map[string][]labels.Label{}
	reads := []func(context.Context) error{
		func(ctx context.Context) (err error) { as, err = s.assigneesOf(ctx, ids); return },
		func(ctx context.Context) error { return s.fillEstimates(ctx, refs) },
		func(ctx context.Context) error { return s.fillTypes(ctx, ps, refs) },
	}
	if len(keys) == 1 {
		for _, p := range ps {
			if len(keys[p.ID]) > 0 {
				reads = append(reads, func(ctx context.Context) (err error) {
					ls[p.ID], err = s.labels.ForSubjects(ctx, p, "issue", keys[p.ID])
					return
				})
			}
		}
	} else if len(keys) > 1 { // varios proyectos: una consulta para todos
		reads = append(reads, func(ctx context.Context) error {
			all, err := s.labels.ForSubjectsAcross(ctx, "issue", keys)
			maps.Copy(ls, all)
			return err
		})
	}
	if err := db.Juntas(ctx, reads...); err != nil {
		return nil, err
	}
	for i := range items {
		items[i].Assignees = as[items[i].ID]
		items[i].Labels = ls[items[i].ProjectID][strconv.Itoa(items[i].Number)]
	}
	return items, nil
}

// likeLiteral deja el texto libre como texto en LIKE: % y _ no son comodines.
var likeLiteral = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// params traduce la búsqueda a parámetros de la consulta. empty = no puede haber resultados (no hay proyectos, la persona
// que `menciona:` no existe, ningún issue contiene el texto, los que nombra `asignado:` no tienen nada asignado o la búsqueda
// pasa de MaxValues). Las etiquetas y el hito se comparan por nombre en la propia consulta, así que valen igual en un
// proyecto que en varios.
func (s *Service) params(ctx context.Context, ps []conv.Project, q Query) (store.ListIssuesParams, bool, error) {
	// Si los fijados van arriba se decide con lo que se escribió, no con los nombres ya cambiados.
	plain := q.Sort == "" && (q.String() == "is:open" || q.String() == "")
	q = CurrentNames(ctx, s.q, q)
	pr := store.ListIssuesParams{
		State: q.State, Reason: q.Reason, Kind: q.Kind, TypeName: q.TypeName, Status: q.Status, Author: q.Author, AuthorKind: q.AuthorKind,
		Milestone: q.Milestone, Assignee: q.Assignee, AssigneeKind: q.AssigneeKind, NoLabel: q.NoLabel, Sort: q.Sort,
		NotLabels: []string{}, Commenter: q.Commenter, Involves: q.Involves,
		LabelNames: append([]string{}, q.Labels...), ProjectIds: make([]uuid.UUID, 0, len(ps)), MaxRows: PerPage,
		Parent: int32(q.Parent), NoParent: q.NoParent, Children: q.Children, Blocked: q.Blocked, Blocks: q.Blocks, PinnedOnly: q.Pinned, AcceptedOnly: q.Accepted,
		Estimated: q.Estimated, Response: q.Response, Dated: q.Dated, Overdue: q.Overdue,
		DueFrom: dayStamp(q.Due.From), DueTo: dayStamp(q.Due.To),
		// Los fijados van arriba solo en la lista sin filtros: con una búsqueda, el orden es el de la búsqueda.
		PinnedFirst: len(ps) == 1 && plain,
		AnyLabels:   append([]string{}, q.AnyLabels...), AnyAuthors: lowered(q.Authors), NotAuthors: lowered(q.NotAuthors),
		AnyAssignees: lowered(q.Assignees), NotAssignees: lowered(q.NotAssignees), NotMilestones: lowered(q.NotMilestones),
		CreatedFrom: stamp(q.Created.From), CreatedTo: stamp(q.Created.To), UpdatedFrom: stamp(q.Updated.From),
		UpdatedTo: stamp(q.Updated.To), ClosedFrom: stamp(q.Closed.From), ClosedTo: stamp(q.Closed.To),
	}
	if q.Text != "" {
		pr.TextMatches = []uuid.UUID{} // con texto nunca va nulo, que sería no filtrar por él
	}
	lo, hi := q.EstimateBounds()
	if lo != nil {
		v := int32(*lo)
		pr.EstimateMin = &v
	}
	if hi != nil {
		v := int32(*hi)
		pr.EstimateMax = &v
	}
	for _, p := range ps {
		pr.ProjectIds = append(pr.ProjectIds, p.ID)
	}
	if q.TooBig {
		pr.ProjectIds = pr.ProjectIds[:0] // quien pide filas sin contar mira los proyectos para saber si hay algo que leer
		return pr, true, nil
	}
	if len(pr.ProjectIds) == 0 {
		return pr, true, nil
	}
	var err error
	if pr.CrossReadable, err = s.crossReadable(ctx, pr.ProjectIds); err != nil {
		return pr, false, err
	}
	// La cola es de los miembros: en los demás proyectos no se filtra por ella, se quedan fuera.
	if q.Queued != "" {
		pr.Queued, pr.QueueProjects = q.Queued, []uuid.UUID{}
		for _, id := range pr.ProjectIds {
			if conv.IsMember(ctx, id) {
				pr.QueueProjects = append(pr.QueueProjects, id)
			}
		}
	}
	for _, n := range q.Numbers {
		pr.OnlyNumbers = append(pr.OnlyNumbers, int32(n))
	}
	for _, l := range q.NotLabels {
		pr.NotLabels = append(pr.NotLabels, strings.ToLower(l))
	}
	if q.Involves != "" { // un agente no tiene cuenta: sus menciones se buscan por nombre
		if u, err := s.q.AssigneeUser(ctx, q.Involves); err == nil {
			pr.InvolvesUser = u.ID
		}
	}
	if q.Mentions != "" {
		u, err := s.q.AssigneeUser(ctx, q.Mentions)
		if err != nil {
			return pr, true, nil
		}
		pr.MentionedUser = u.ID
	}
	// El texto se busca una sola vez: la lista y la cuenta reciben los issues que lo cumplen.
	if q.Text != "" {
		ids, err := s.q.IssuesMatchingText(ctx, store.IssuesMatchingTextParams{ProjectIds: pr.ProjectIds, Text: likeLiteral.Replace(q.Text)})
		if err != nil || len(ids) == 0 {
			return pr, true, err
		}
		pr.TextMatches = ids
		return pr, false, nil
	}
	ids, err := s.assignedTo(ctx, q, pr.ProjectIds)
	if err != nil || ids != nil && len(ids) == 0 {
		return pr, true, err
	}
	pr.TextMatches = ids
	return pr, false, nil
}

// maxAssigned es hasta cuántas asignaciones una búsqueda parte de ellas: el mismo tope con el que ListIssues va por el índice.
const maxAssigned = 1000

// assignedTo son los issues donde está asignado alguno de los que nombra la búsqueda, para estrecharla a ellos. La consulta
// vuelve a comprobar el asignado, así que aquí basta con que no falte ninguno. nil: no se estrecha (no filtra por nombre, o
// son tantos que es mejor recorrer la lista en su orden); vacío: no hay resultados.
func (s *Service) assignedTo(ctx context.Context, q Query, projects []uuid.UUID) ([]uuid.UUID, error) {
	p := store.IssuesAssignedToParams{ProjectIds: projects, Names: lowered(q.Assignees), MaxRows: maxAssigned + 1}
	if len(p.Names) == 0 {
		// `*` y `ninguno` no son un nombre.
		if q.Assignee == "" || q.Assignee == "*" || q.Assignee == "ninguno" {
			return nil, nil
		}
		p.Name = q.Assignee
	}
	ids, err := s.q.IssuesAssignedTo(ctx, p)
	if err != nil || len(ids) > maxAssigned {
		return nil, err
	}
	return append([]uuid.UUID{}, ids...), nil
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
	rows, params, err := s.matching(ctx, ps, q, skip, max)
	if err != nil || len(params.ProjectIds) == 0 {
		return nil, 0, err
	}
	// Los datos de la página y el total no dependen entre sí.
	var items []Issue
	var total int
	err = db.Juntas(ctx,
		func(ctx context.Context) (err error) { items, err = s.decorate(ctx, ps, rows); return },
		func(ctx context.Context) (err error) { total, err = s.total(ctx, params, skip, max, len(rows)); return })
	return items, total, err
}

// rows es una página sin contar el total. Si no puede haber resultados, los parámetros salen sin proyectos.
func (s *Service) rows(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]Issue, store.ListIssuesParams, error) {
	rows, params, err := s.matching(ctx, ps, q, skip, max)
	if err != nil || len(params.ProjectIds) == 0 {
		return nil, params, err
	}
	items, err := s.decorate(ctx, ps, rows)
	return items, params, err
}

// matching son las filas de la página, sin sus datos aparte.
func (s *Service) matching(ctx context.Context, ps []conv.Project, q Query, skip, max int) ([]store.ListIssuesRow, store.ListIssuesParams, error) {
	params, empty, err := s.params(ctx, ps, q)
	if err != nil || empty {
		return nil, store.ListIssuesParams{}, err
	}
	params.MaxRows, params.SkipRows = int32(max), int32(skip)
	rows, err := s.q.ListIssues(ctx, params)
	if err != nil {
		return nil, store.ListIssuesParams{}, err
	}
	return rows, params, nil
}
