package proposals

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/antes"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

// PerPage es el tamaño de página de la lista.
const PerPage = 30

// Query es una búsqueda de propuestas, con la misma sintaxis que la del Tronco y la de Issues:
// `is:abierta etiqueta:bug autor:ana revisor:yo is:sin-revisar orden:comentadas texto libre`. Cada filtro tiene su nombre en español y en inglés;
// un valor con espacios va entre comillas.
type Query struct {
	State      string   // open | merged | closed | "" (todas)
	Draft      string   // borrador | lista | "" (las dos). «lista» = abierta, ni borrador ni esperando una aprobación
	Author     string   // nombre de quien la subió; `yo` se cambia por Me al buscar
	AuthorKind string   // user | agent
	Review     string   // sin-revisar (solo comentó la autora) | comentada | cambios-pedidos | aprobada (de la versión actual)
	Stale      bool     // la comprobación «aplica» falla: necesita ponerse al día
	Waiting    bool     // abierta con la unión pedida: se une sola cuando pase la verificación
	Blocked    bool     // is:bloqueada
	Labels     []string // todas deben estar puestas
	NotLabels  []string // ninguna puede estarlo (`-etiqueta:`)
	Reviewer   string   // revisor:<nombre>: se le pidió revisar y no ha comentado desde entonces
	Assignee   string   // asignado:<nombre>: la tiene asignada; «ninguno» (o sin:responsable): no tiene a nadie
	ReviewedBy string   // revisado-por:<nombre>: dejó un veredicto
	Commenter  string   // comenta:<nombre>
	Involves   string   // participa:<nombre>: la subió, se le pidió revisar, comentó o la mencionaron
	NoLabel    bool
	Milestone  string // hito:<título>
	NoHito     bool   // no:hito
	Path       string // ruta:<archivo o carpeta>: su versión actual lo toca
	Text       string
	Sort       string // recientes (por defecto) | antiguas | comentadas | actividad
	Page       int
	Limit      int    // 0 = PerPage
	Me         string // quien mira (para `yo`); no se escribe en la búsqueda
}

// Orden de la lista.
const (
	SortRecent   = ""
	SortOldest   = "antiguas"
	SortComments = "comentadas"
	SortActivity = "actividad"
)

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
		v := unquote(val)
		switch strings.ToLower(name) {
		case "is", "es":
			if !out.applyIs(strings.ToLower(v)) {
				rest = append(rest, tok)
			}
		case "etiqueta", "label":
			out.Labels = append(out.Labels, v)
		case "hito", "milestone":
			out.Milestone = v
		case "ruta", "path":
			out.Path = strings.Trim(v, "/")
		case "autor", "author":
			out.Author = strings.TrimPrefix(v, "@")
		case "-etiqueta", "-label":
			out.NotLabels = append(out.NotLabels, v)
		case "revisor", "review-requested":
			out.Reviewer = strings.TrimPrefix(v, "@")
		case "asignado", "assignee":
			out.Assignee = strings.TrimPrefix(v, "@")
		case "revisado-por", "reviewed-by":
			out.ReviewedBy = strings.TrimPrefix(v, "@")
		case "comenta", "commenter":
			out.Commenter = strings.TrimPrefix(v, "@")
		case "participa", "involves":
			out.Involves = strings.TrimPrefix(v, "@")
		case "no", "sin":
			switch strings.ToLower(v) {
			case "label", "etiqueta":
				out.NoLabel = true
			case "milestone", "hito":
				out.NoHito = true
			case "assignee", "asignado", "responsable":
				out.Assignee = "ninguno"
			default:
				rest = append(rest, tok)
			}
		case "sort", "orden":
			switch strings.ToLower(v) {
			case "antiguas", "antiguos", "oldest", "created-asc":
				out.Sort = SortOldest
			case "comentadas", "comentados", "comments", "comments-desc":
				out.Sort = SortComments
			case "actividad", "actualizadas", "updated", "updated-desc":
				out.Sort = SortActivity
			case "recientes", "newest", "created-desc":
				out.Sort = SortRecent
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

func (q *Query) applyIs(v string) bool {
	switch v {
	case "open", "abierta", "abiertas", "abierto":
		q.State = StateOpen
	case "merged", "unida", "unidas":
		q.State = StateMerged
	case "closed", "cerrada", "cerradas":
		q.State = StateClosed
	case "draft", "borrador", "borradores":
		q.State, q.Draft = StateOpen, "borrador"
	case "ready", "lista", "listas":
		q.State, q.Draft = StateOpen, "lista"
	case "unreviewed", "sin-revisar", "sinrevisar":
		q.Review = "sin-revisar"
	case "commented", "comentada", "comentadas":
		q.Review = "comentada"
	case "changes-requested", "cambios-pedidos":
		q.State, q.Review = StateOpen, "cambios-pedidos"
	case "approved", "aprobada", "aprobadas":
		q.State, q.Review = StateOpen, "aprobada"
	case "stale", "desactualizada", "desactualizadas", "atrasada", "atrasadas":
		q.State, q.Stale = StateOpen, true
	case "waiting", "auto-merge", "esperando", "unir-cuando-pase":
		q.State, q.Waiting = StateOpen, true
	case "blocked", "bloqueada", "bloqueadas": // depende de otra, o va encima de una, que no ha entrado
		q.State, q.Blocked = StateOpen, true
	case "agent", "agente":
		q.AuthorKind = "agent"
	case "person", "persona", "humano":
		q.AuthorKind = "user"
	default:
		return false
	}
	return true
}

// String vuelve a escribir la búsqueda en su forma canónica.
func (q Query) String() string { return q.write(func(w string) string { return w }) }

// StringIn es String con las palabras en el idioma de ctx: lo que se muestra en la caja y en los enlaces.
func (q Query) StringIn(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES {
		return q.String()
	}
	return q.write(func(w string) string {
		if en, ok := enIngles[w]; ok {
			return en
		}
		return w
	})
}

// enIngles son las palabras de la búsqueda en inglés; ParseQuery entiende las dos.
var enIngles = map[string]string{
	"borrador": "draft", "lista": "ready", "abierta": "open", "unida": "merged", "cerrada": "closed",
	"desactualizada": "stale", "esperando": "waiting", "bloqueada": "blocked", "sin-revisar": "unreviewed",
	"comentada": "commented", "cambios-pedidos": "changes-requested", "aprobada": "approved", "agente": "agent", "persona": "person",
	"etiqueta": "label", "autor": "author", "revisor": "review-requested", "revisado-por": "reviewed-by", "asignado": "assignee",
	"comenta": "commenter", "participa": "involves", "yo": "me", "hito": "milestone", "ruta": "path",
	"orden": "sort", "antiguas": "oldest", "comentadas": "comments", "actividad": "updated",
}

func (q Query) write(w func(string) string) string {
	var p []string
	switch {
	case q.Draft == "borrador":
		p = append(p, "is:"+w("borrador"))
	case q.Draft == "lista":
		p = append(p, "is:"+w("lista"))
	case q.State == StateOpen:
		p = append(p, "is:"+w("abierta"))
	case q.State == StateMerged:
		p = append(p, "is:"+w("unida"))
	case q.State == StateClosed:
		p = append(p, "is:"+w("cerrada"))
	}
	if q.Stale {
		p = append(p, "is:"+w("desactualizada"))
	}
	if q.Waiting {
		p = append(p, "is:"+w("esperando"))
	}
	if q.Blocked {
		p = append(p, "is:"+w("bloqueada"))
	}
	switch q.Review {
	case "sin-revisar":
		p = append(p, "is:"+w("sin-revisar"))
	case "comentada", "cambios-pedidos", "aprobada":
		p = append(p, "is:"+w(q.Review))
	}
	for _, l := range q.Labels {
		p = append(p, w("etiqueta")+":"+quote(l))
	}
	if q.NoLabel {
		p = append(p, "no:"+w("etiqueta"))
	}
	for _, l := range q.NotLabels {
		p = append(p, "-"+w("etiqueta")+":"+quote(l))
	}
	for _, f := range [...]struct{ name, v string }{{"autor", q.Author}, {"revisor", q.Reviewer}, {"revisado-por", q.ReviewedBy}, {"asignado", q.Assignee}, {"comenta", q.Commenter}, {"participa", q.Involves}} {
		if f.v != "" {
			v := f.v
			if strings.EqualFold(v, "yo") {
				v = w("yo")
			}
			p = append(p, w(f.name)+":"+quote(v))
		}
	}
	if q.Milestone != "" {
		p = append(p, w("hito")+":"+quote(q.Milestone))
	}
	if q.NoHito {
		p = append(p, "no:"+w("hito"))
	}
	if q.Path != "" {
		p = append(p, w("ruta")+":"+quote(q.Path))
	}
	switch q.AuthorKind {
	case "agent":
		p = append(p, "is:"+w("agente"))
	case "user":
		p = append(p, "is:"+w("persona"))
	}
	if q.Sort != "" {
		p = append(p, w("orden")+":"+w(q.Sort))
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
	Items   []Proposal
	Total   int // con los filtros, en el estado pedido
	Open    int // con los mismos filtros pero en cada estado
	Merged  int
	Closed  int
	Page    int
	Pages   int
	Unknown bool // la búsqueda nombra una etiqueta que no existe
}

// params traduce la búsqueda a parámetros de la consulta. empty = no puede haber resultados (una etiqueta que no existe).
func (s *Service) params(ctx context.Context, p store.Project, q Query) (store.SearchProposalsParams, bool, error) {
	per := q.Limit
	if per <= 0 || per > 100 {
		per = PerPage
	}
	self := func(v string) string {
		if (strings.EqualFold(v, "yo") || strings.EqualFold(v, "me")) && q.Me != "" {
			return q.Me
		}
		return antes.Now(ctx, s.q, v) // con un nombre de antes se busca lo de la misma cuenta
	}
	pr := store.SearchProposalsParams{
		ProjectID: p.ID, State: q.State, Draft: q.Draft, Author: self(q.Author), Reviewer: self(q.Reviewer), Assignee: self(q.Assignee), ReviewedBy: self(q.ReviewedBy), Commenter: self(q.Commenter), Involves: self(q.Involves),
		NotLabelIds: []uuid.UUID{}, AuthorKind: q.AuthorKind, Review: q.Review, Stale: q.Stale, Waiting: q.Waiting, Blocked: q.Blocked,
		NoLabel: q.NoLabel, Milestone: q.Milestone, NoMilestone: q.NoHito, Path: q.Path, Text: q.Text, Sort: q.Sort, LabelIds: []uuid.UUID{}, MaxRows: int32(per),
	}
	if pr.Involves != "" { // sin cuenta con ese nombre (un agente) quedan la autoría, los comentarios y las menciones por nombre
		if u, err := s.q.AssigneeUser(ctx, pr.Involves); err == nil {
			pr.InvolvesUser = u.ID
		}
	}
	if len(q.Labels) > 0 || len(q.NotLabels) > 0 {
		if s.labels == nil {
			return pr, len(q.Labels) > 0, nil
		}
		all, err := s.labels.Effective(ctx, s.cp(ctx, p))
		if err != nil {
			return pr, false, err
		}
		byName := map[string]uuid.UUID{}
		for _, l := range all {
			byName[strings.ToLower(l.Name)] = l.ID
		}
		for _, n := range q.Labels {
			id, ok := byName[strings.ToLower(n)]
			if !ok {
				return pr, true, nil
			}
			pr.LabelIds = append(pr.LabelIds, id)
		}
		for _, n := range q.NotLabels { // una que no existe no quita nada
			if id, ok := byName[strings.ToLower(n)]; ok {
				pr.NotLabelIds = append(pr.NotLabelIds, id)
			}
		}
	}
	return pr, false, nil
}

// Search ejecuta la búsqueda y devuelve una página con las cifras de cada estado.
func (s *Service) Search(ctx context.Context, p store.Project, q Query) (Result, error) {
	if q.Page < 1 {
		q.Page = 1
	}
	params, empty, err := s.params(ctx, p, q)
	if err != nil {
		return Result{}, err
	}
	res := Result{Page: q.Page}
	if empty {
		res.Unknown = len(q.Labels) > 0
		return res, nil
	}
	count := func(state string) (int, error) {
		cp := params
		cp.State, cp.MaxRows, cp.SkipRows, cp.Sort = state, 1, 0, ""
		rows, err := s.q.SearchProposals(ctx, cp)
		if err != nil || len(rows) == 0 {
			return 0, err
		}
		return int(rows[0].TotalCount), nil
	}
	if res.Open, err = count(StateOpen); err != nil {
		return res, err
	}
	if res.Merged, err = count(StateMerged); err != nil {
		return res, err
	}
	if res.Closed, err = count(StateClosed); err != nil {
		return res, err
	}
	switch q.State {
	case StateOpen:
		res.Total = res.Open
	case StateMerged:
		res.Total = res.Merged
	case StateClosed:
		res.Total = res.Closed
	default:
		res.Total = res.Open + res.Merged + res.Closed
	}
	per := int(params.MaxRows)
	res.Pages = (res.Total + per - 1) / per
	params.SkipRows = int32((q.Page - 1) * per)
	res.Items, err = s.rows(ctx, params)
	return res, err
}

// rows es la consulta de la lista con sus filas ya leídas.
func (s *Service) rows(ctx context.Context, params store.SearchProposalsParams) ([]Proposal, error) {
	rows, err := s.q.SearchProposals(ctx, params)
	if err != nil {
		return nil, err
	}
	var out []Proposal
	for _, r := range rows {
		pr := fromRow(store.Proposal{
			ID: r.ID, ProjectID: r.ProjectID, Number: r.Number, Title: r.Title, State: r.State, Trunk: r.Trunk, Rev: r.Rev, BaseTx: r.BaseTx,
			AuthorKind: r.AuthorKind, AuthorID: r.AuthorID, AuthorName: r.AuthorName, AuthorDisplay: r.AuthorDisplay, SourceProjectID: r.SourceProjectID,
			SourceFromTx: r.SourceFromTx, SourceToTx: r.SourceToTx, SourceTrunk: r.SourceTrunk, MergedTx: r.MergedTx, MergedByName: r.MergedByName, MergedAt: r.MergedAt,
			Authorship: r.Authorship, ClosedBy: r.ClosedBy, CloseReason: r.CloseReason, ClosedAt: r.ClosedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			Draft: r.Draft, PendingApproval: r.PendingApproval, PendingByName: r.PendingByName, PendingAt: r.PendingAt,
			BelowNumber: r.BelowNumber, BelowRev: r.BelowRev, MilestoneID: r.MilestoneID,
		})
		pr.Files, pr.Added, pr.Removed = int(r.Files), int(r.Added), int(r.Removed)
		pr.Comments = int(r.CommentCount)
		pr.ActivityAt = r.ActivityAt.Time
		out = append(out, pr)
	}
	return out, nil
}

// OpenOnPath son las propuestas abiertas, borradores incluidos, cuya versión actual toca ese archivo o carpeta, las más nuevas
// primero, hasta limit; total es cuántas hay. Es la búsqueda `ruta:` en una sola consulta, sin las cuentas por estado.
func (s *Service) OpenOnPath(ctx context.Context, p store.Project, path string, limit int) ([]Proposal, int, error) {
	params, _, err := s.params(ctx, p, Query{State: StateOpen, Path: path, Limit: limit})
	if err != nil {
		return nil, 0, err
	}
	rows, err := s.q.SearchProposals(ctx, params)
	if err != nil || len(rows) == 0 {
		return nil, 0, err
	}
	out := make([]Proposal, len(rows))
	for i, r := range rows {
		out[i] = Proposal{Number: int(r.Number), Title: r.Title, State: r.State, Draft: r.Draft, Rev: int(r.Rev),
			Author: Person{Kind: r.AuthorKind, Handle: r.AuthorName}, UpdatedAt: r.UpdatedAt.Time}
	}
	return out, int(rows[0].TotalCount), nil
}
