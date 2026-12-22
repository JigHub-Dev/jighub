package proposals

import (
	"context"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// PerPage es el tamaño de página de la lista.
const PerPage = 30

// Query es una búsqueda de propuestas, con la misma sintaxis que la del Tronco y la de Issues:
// `is:abierta etiqueta:bug autor:ana is:sin-revisar orden:comentadas texto libre`. Cada filtro tiene su nombre en español y en inglés;
// un valor con espacios va entre comillas.
type Query struct {
	State      string   // open | merged | closed | "" (todas)
	Draft      string   // borrador | lista | "" (las dos). «lista» = abierta, ni borrador ni esperando una aprobación
	Author     string   // nombre de quien la subió; `yo` se cambia por Me al buscar
	AuthorKind string   // user | agent
	Review     string   // sin-revisar (nadie más que la autora comentó) | comentada
	Stale      bool     // la comprobación «aplica» falla: necesita ponerse al día
	Labels     []string // todas deben estar puestas
	NoLabel    bool
	Text       string
	Sort       string // recientes (por defecto) | antiguas | comentadas | actividad
	Page       int
	Limit      int    // 0 = PerPage
	Me         string // quien mira (para `autor:yo`); no se escribe en la búsqueda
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
		case "autor", "author":
			out.Author = strings.TrimPrefix(v, "@")
		case "no", "sin":
			switch strings.ToLower(v) {
			case "label", "etiqueta":
				out.NoLabel = true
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
	case "stale", "desactualizada", "desactualizadas", "atrasada", "atrasadas":
		q.State, q.Stale = StateOpen, true
	case "agent", "agente":
		q.AuthorKind = "agent"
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
	switch {
	case q.Draft == "borrador":
		p = append(p, "is:borrador")
	case q.Draft == "lista":
		p = append(p, "is:lista")
	case q.State == StateOpen:
		p = append(p, "is:abierta")
	case q.State == StateMerged:
		p = append(p, "is:unida")
	case q.State == StateClosed:
		p = append(p, "is:cerrada")
	}
	if q.Stale {
		p = append(p, "is:desactualizada")
	}
	switch q.Review {
	case "sin-revisar":
		p = append(p, "is:sin-revisar")
	case "comentada":
		p = append(p, "is:comentada")
	}
	for _, l := range q.Labels {
		p = append(p, "etiqueta:"+quote(l))
	}
	if q.NoLabel {
		p = append(p, "no:etiqueta")
	}
	if q.Author != "" {
		p = append(p, "autor:"+quote(q.Author))
	}
	switch q.AuthorKind {
	case "agent":
		p = append(p, "is:agente")
	case "user":
		p = append(p, "is:persona")
	}
	if q.Sort != "" {
		p = append(p, "orden:"+q.Sort)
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
	author := q.Author
	if (strings.EqualFold(author, "yo") || strings.EqualFold(author, "me")) && q.Me != "" {
		author = q.Me
	}
	pr := store.SearchProposalsParams{
		ProjectID: p.ID, State: q.State, Draft: q.Draft, Author: author, AuthorKind: q.AuthorKind, Review: q.Review, Stale: q.Stale,
		NoLabel: q.NoLabel, Text: q.Text, Sort: q.Sort, LabelIds: []uuid.UUID{}, MaxRows: int32(per),
	}
	if len(q.Labels) > 0 {
		if s.labels == nil {
			return pr, true, nil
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
	rows, err := s.q.SearchProposals(ctx, params)
	if err != nil {
		return res, err
	}
	for _, r := range rows {
		pr := fromRow(store.Proposal{
			ID: r.ID, ProjectID: r.ProjectID, Number: r.Number, Title: r.Title, State: r.State, Trunk: r.Trunk, Rev: r.Rev, BaseTx: r.BaseTx,
			AuthorKind: r.AuthorKind, AuthorID: r.AuthorID, AuthorName: r.AuthorName, AuthorDisplay: r.AuthorDisplay, SourceProjectID: r.SourceProjectID,
			SourceFromTx: r.SourceFromTx, SourceToTx: r.SourceToTx, MergedTx: r.MergedTx, MergedByName: r.MergedByName, MergedAt: r.MergedAt,
			Authorship: r.Authorship, ClosedBy: r.ClosedBy, CloseReason: r.CloseReason, ClosedAt: r.ClosedAt, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
			Draft: r.Draft, PendingApproval: r.PendingApproval, PendingByName: r.PendingByName, PendingAt: r.PendingAt,
		})
		pr.Files, pr.Added, pr.Removed = int(r.Files), int(r.Added), int(r.Removed)
		pr.Comments = int(r.CommentCount)
		pr.ActivityAt = r.ActivityAt.Time
		res.Items = append(res.Items, pr)
	}
	return res, nil
}
