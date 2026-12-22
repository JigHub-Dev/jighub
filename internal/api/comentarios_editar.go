package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Editar un comentario propio de un issue, una propuesta o un cambio (lo que en la web hace «Editar»). Solo comentarios, no la
// descripción (esa va por el PATCH del issue, de la propuesta o del cambio), y solo de quien llama: corregir lo que escribió
// otra persona es moderar y sigue siendo de la web.

type commentEditIn struct {
	Body string `json:"body"`
}

const noSuchComment = "No existe ese comentario ahí."

// editable es la puerta común: proyecto legible, permiso de comentar, bloqueos y límites. Si algo falla, ya respondió.
func (a *API) editable(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, store.Project, conv.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return r, p, cp, false
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	return r, p, cp, good
}

func (a *API) issueCommentEdit(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if _, err := a.iss.Issues.Get(r.Context(), cp, n); err != nil {
		a.failIssue(w, err)
		return
	}
	// La regla de quién edita en un issue bloqueado o transferido se mira en la transacción que escribe.
	triage := a.can(r.Context(), c, authz.ProjectLand, p)
	ctx := conv.WithGuard(a.triageCtx(r, c, p), a.iss.Issues.TextGuard(cp, n, c.convActor(), triage, true))
	a.editOwnComment(w, r.WithContext(ctx), c, a.iss.Conv, p, issues.Subject(cp, n), func(w http.ResponseWriter, err error) {
		if errors.Is(err, issues.ErrAuthorEdit) {
			fail(w, http.StatusForbidden, "locked", err.Error())
			return
		}
		a.failIssue(w, err)
	})
}

func (a *API) propCommentEdit(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return
	}
	a.editOwnComment(w, r.WithContext(a.triageCtx(r, c, p)), c, a.t.Conv, p, proposals.Subject(cp, pr.Number), a.failConv)
}

func (a *API) changeCommentEdit(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	a.editOwnComment(w, r.WithContext(a.triageCtx(r, c, p)), c, a.t.Conv, p, a.landSubject(cp, tx), a.failConv)
}

// editOwnComment comprueba que {id} es un comentario de ese asunto y de quien llama, y le cambia el texto. A quien no lo
// escribió se le dice que no es suyo; un borrador de revisión ajeno no existe.
func (a *API) editOwnComment(w http.ResponseWriter, r *http.Request, c caller, cs *conv.Service, p store.Project, sub conv.Subject, failed func(http.ResponseWriter, error)) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	cm, err := cs.Comment(r.Context(), id)
	if err != nil && !errors.Is(err, conv.ErrNotFound) {
		failed(w, err)
		return
	}
	if err != nil || cm.ProjectID != p.ID || cm.SubjectKind != sub.Kind || cm.SubjectKey != sub.Key || cm.Role != "comment" || cm.DeletedAt.Valid ||
		cm.PendingBy != nil && *cm.PendingBy != c.actor.ID {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	if cm.AuthorID == nil || *cm.AuthorID != c.actor.ID {
		fail(w, http.StatusForbidden, "forbidden", "Solo puedes editar lo que escribiste tú.")
		return
	}
	var in commentEditIn
	if !readJSON(w, r, &in) {
		return
	}
	out, err := cs.EditComment(r.Context(), id, c.convActor(), in.Body)
	if err != nil {
		failed(w, err)
		return
	}
	_ = json.NewEncoder(w).Encode(commentJSON{ID: out.ID.String(), Author: assigneeJSON{Handle: out.AuthorName, Kind: kindOf(out.AuthorKind)}, Body: out.Body, CreatedAt: out.CreatedAt.Time})
}
