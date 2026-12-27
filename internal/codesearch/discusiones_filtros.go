package codesearch

// Los filtros de la búsqueda de discusiones: el mismo lenguaje que el de los issues (internal/issues/query.go) más lo propio
// de una discusión (categoría, respondida, quién escribió la respuesta aceptada). Un calificador que las discusiones no
// tienen se rechaza: pasarlo por alto ensancharía el resultado.

import (
	"context"
	"slices"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// DiscussionKinds son los tipos de categoría por los que se filtran las discusiones.
var DiscussionKinds = []string{"general", "pregunta", "anuncio", "encuesta"}

// DiscussionFiltersHint resume el lenguaje: lo dicen la web, la API, MCP y `jh`.
const DiscussionFiltersHint = "autor:, -autor:, etiqueta:, -etiqueta:, sin:etiqueta, categoria:, -categoria:, tipo:, is:abierta, is:cerrada, is:respondida, is:sin-responder, respuesta:agente o respuesta:persona, motivo: (resuelta, desactualizada o duplicada), is:agente, is:persona, comenta:, creado:, actualizado:, org:, proyecto: y orden: (actividad, recientes, antiguos, comentados o votos)" // idioma: no

// ParseDiscussionQuery lee lo escrito en la caja. Lo que no es un calificador queda como texto.
func ParseDiscussionQuery(raw string) (DiscussionFilter, error) {
	raw = strings.TrimSpace(raw)
	var f DiscussionFilter
	var others []string
	used := false
	for _, tok := range issues.SplitTerms(raw) {
		name, val, found := strings.Cut(tok, ":")
		if !found || val == "" || !f.applyOwn(strings.ToLower(name), val) {
			others = append(others, tok)
			continue
		}
		used = true
	}
	q := issues.ParseQuery(strings.Join(others, " "))
	if q.TooBig {
		return DiscussionFilter{}, idioma.NuevoError(textos.CodigoBuscaTwentyValues)
	}
	if extra := notForDiscussions(q); extra != nil {
		return DiscussionFilter{}, &twoError{
			es: textos.CodigoBuscaDiscNoFilter.T(ctxES, extra(ctxES), DiscussionFiltersHint),
			en: textos.CodigoBuscaDiscNoFilter.T(ctxEN, extra(ctxEN), textos.CodigoBuscaDiscFilters.T(ctxEN)),
		}
	}
	switch q.State {
	case "open":
		f.State = "abierta"
	case "closed":
		f.State = "cerrada"
	}
	if q.Kind == "pregunta" {
		f.Kind = "pregunta"
	}
	if q.Response == issues.NoResponse {
		f.Answered = "no"
	}
	f.AuthorKind, f.Commenter, f.Org, f.Projects = q.AuthorKind, q.Commenter, q.Org, q.Projects
	f.Authors = q.Authors
	if q.Author != "" {
		f.Authors = []string{strings.TrimPrefix(q.Author, "@")}
	}
	f.NotAuthors, f.NoLabel, f.Created, f.Updated = q.NotAuthors, q.NoLabel, q.Created, q.Updated
	f.LabelGroups = append(f.LabelGroups, q.Labels...)
	f.LabelGroups = append(f.LabelGroups, q.AnyLabels...)
	f.NotLabels = q.NotLabels
	f.Text = q.Text
	// Sin ningún filtro, el texto es lo escrito, tal cual.
	f.Qualified = used || q.String() != q.Text
	if !f.Qualified {
		f.Text = raw
	}
	return f, nil
}

// applyOwn atiende los calificadores propios de las discusiones. false = que lo lea el lenguaje de los issues.
func (f *DiscussionFilter) applyOwn(name, val string) bool {
	v := strings.ToLower(issues.UnquoteTerm(val))
	switch name {
	case "is", "es":
		switch v {
		case "abierta", "abiertas":
			f.State = "abierta"
		case "cerrada", "cerradas":
			f.State = "cerrada"
		case "respondida", "respondidas", "answered":
			f.Answered = "si"
		case "sin-responder", "unanswered":
			f.Answered = "no"
		default:
			return false
		}
	case "respondida", "answered":
		switch v {
		case "si", "sí", "yes", "true": // idioma: no
			f.Answered = "si"
		case "no", "false":
			f.Answered = "no"
		default:
			return false
		}
	case "respuesta", "answer":
		switch v {
		case "agente", "agent":
			f.AnsweredBy = "agent"
		case "persona", "person", "humano":
			f.AnsweredBy = "user"
		case "si", "sí", "yes": // idioma: no
			f.Answered = "si"
		case "no", "ninguna":
			f.Answered = "no"
		default:
			return false
		}
	case "motivo", "razon", "razón", "reason": // idioma: no
		switch v {
		case "resuelta", "resolved":
			f.Reason = "resolved"
		case "desactualizada", "outdated":
			f.Reason = "outdated"
		case "duplicada", "duplicate":
			f.Reason = "duplicate"
		default:
			return false
		}
	case "categoria", "categoría", "category": // idioma: no
		vs := issues.ListValues(strings.ToLower(val))
		if len(vs) == 0 || len(f.Categories)+len(vs) > issues.MaxValues {
			return false
		}
		f.Categories = append(f.Categories, vs...)
	case "-categoria", "-categoría", "-category": // idioma: no
		vs := issues.ListValues(strings.ToLower(val))
		if len(vs) == 0 || len(f.NotCategories)+len(vs) > issues.MaxValues {
			return false
		}
		f.NotCategories = append(f.NotCategories, vs...)
	case "tipo", "type":
		if !slices.Contains(DiscussionKinds, v) {
			return false
		}
		f.Kind = v
	case "orden", "sort":
		switch v {
		case "relevancia":
			f.Sort = ""
		case "actividad", "actualizados", "actualizado", "updated":
			f.Sort = "actividad"
		case "recientes", "newest", "creado", "created":
			f.Sort = "recientes"
		case "antiguos", "oldest":
			f.Sort = "antiguos"
		case "comentados", "comentarios", "comments":
			f.Sort = "comentados"
		case "votos", "votes":
			f.Sort = "votos"
		default:
			return false
		}
	default:
		return false
	}
	return true
}

// notForDiscussions nombra el primer filtro de issues que aquí no significa nada; nil si todos valen. Un «categoria:» con
// demasiados valores llega al texto y no pasa por aquí.
func notForDiscussions(q issues.Query) func(context.Context) string {
	switch {
	case q.Assignee != "" || len(q.Assignees) > 0 || len(q.NotAssignees) > 0 || q.AssigneeKind != "":
		return textos.CodigoBuscaNfAssignee.T
	case q.Milestone != "" || len(q.NotMilestones) > 0:
		return textos.CodigoBuscaNfMilestone.T
	case q.TypeName != "" || (q.Kind != "" && q.Kind != "pregunta"):
		return textos.CodigoBuscaNfIssueType.T
	case q.Status != "":
		return textos.CodigoBuscaNfColumn.T
	case q.Reason != "":
		return textos.CodigoBuscaNfReason.T
	case q.Involves != "":
		return textos.CodigoBuscaNfInvolves.T
	case q.Mentions != "":
		return textos.CodigoBuscaNfMentions.T
	case len(q.Estimate) > 0 || q.Estimated != "":
		return textos.CodigoBuscaNfEstimate.T
	case !q.Due.IsZero() || q.Dated != "" || q.Overdue:
		return textos.CodigoBuscaNfDue.T
	case !q.Closed.IsZero():
		return textos.CodigoBuscaNfClosed.T
	case q.Parent > 0 || q.NoParent || q.Children != "":
		return textos.CodigoBuscaNfSubIssues.T
	case q.Blocked != "" || q.Blocks != "":
		return textos.CodigoBuscaNfBlocking.T
	case q.Queued != "":
		return textos.CodigoBuscaNfQueue.T
	case q.Pinned:
		return textos.CodigoBuscaNfPinned.T
	case q.Accepted:
		return textos.CodigoBuscaNfAccepted.T
	case q.Response != "" && q.Response != issues.NoResponse:
		response := q.Response
		return func(ctx context.Context) string { return textos.CodigoBuscaNfResponse.T(ctx, response) }
	case q.Sort != "":
		return textos.CodigoBuscaNfSort.T
	}
	return nil
}

// Resolve cambia `yo` por el nombre de quien mira y un nombre antiguo por el de hoy. me vacío: sin sesión.
func (f *DiscussionFilter) Resolve(ctx context.Context, qr store.Querier, me string) error {
	in := issues.Query{Authors: f.Authors, NotAuthors: f.NotAuthors, Commenter: f.Commenter}
	if me == "" && in.UsesMe() {
		return idioma.NuevoError(textos.CodigoBuscaMeNeedsSignIn)
	}
	out := issues.CurrentNames(ctx, qr, in.Resolve(me))
	f.Authors, f.NotAuthors, f.Commenter = out.Authors, out.NotAuthors, out.Commenter
	return nil
}
