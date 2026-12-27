package api

// Traer lo que se habló de un cambio en la exportación de un proyecto: POST …/changes/{tx}/import-comments (`jh org
// importar`). Como las propuestas importadas: el autor queda como texto «zip:…», sin menciones ni avisos, y las revisiones
// del origen son comentarios: aquí no dan el cambio por revisado.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/md"
	"jighub/internal/store"
)

type changeImportIn struct {
	// Origin es el proyecto del que salió («org/proyecto»).
	Origin   string                `json:"origin"`
	Comments []propImportCommentIn `json:"comments"`
}

type changeImportJSON struct {
	Added    int `json:"added"`
	Existing int `json:"existing"` // ya estaban: no se repiten
}

func (a *API) changeImport(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	for _, act := range []authz.Action{authz.ProjectSettings, authz.ProjectComment} {
		if !a.can(r.Context(), c, act, p) {
			a.deny(w, r, c, act, "project", p.ID.String())
			return
		}
	}
	tx, err := strconv.ParseUint(r.PathValue("tx"), 10, 62)
	if err != nil || tx == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	if _, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	done, good := uploading(w, c)
	if !good {
		return
	}
	defer done()
	r, release, good := a.reserveBody(w, r)
	if !good {
		return
	}
	defer release()
	var in changeImportIn
	if !readBody(w, r, &in, bodyRules{max: propImportMax}) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectSettings); !good { // recibir pudo tardar
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if !reImportOrigin.MatchString(in.Origin) || len(in.Comments) == 0 || len(in.Comments) > propImportComments {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Hacen falta origin (org/proyecto) y de 1 a 500 comentarios.")
		return
	}
	ctx := r.Context()
	if !a.landExists(ctx, p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	now := time.Now()
	list := make([]store.InsertImportedConvCommentParams, 0, len(in.Comments))
	sub := a.landSubject(cp, tx)
	for _, x := range in.Comments {
		if len(x.Body) > propImportTextMax {
			fail(w, http.StatusUnprocessableEntity, "invalid", "Un comentario trae demasiado para importarlo.")
			return
		}
		body, err := md.Neutralize(ctx, x.Body) // el texto de fuera no menciona ni referencia nada de aquí
		if err != nil {
			a.failProp(w, err)
			return
		}
		if strings.TrimSpace(body) == "" {
			continue
		}
		at := x.CreatedAt
		if at.IsZero() || at.After(now) {
			at = now
		}
		list = append(list, store.InsertImportedConvCommentParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key,
			AuthorName: importedAuthor(x.Author), Body: issues.TrimBody(body), CreatedAt: pgtype.Timestamptz{Time: at.Truncate(time.Microsecond), Valid: true}})
	}
	var out changeImportJSON
	err = a.allOrNothing(ctx, func(q store.Querier) error {
		out = changeImportJSON{}
		old, err := q.ListComments(ctx, store.ListCommentsParams{ProjectID: p.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		have := map[string]bool{}
		key := func(author, body string, at time.Time) string {
			return author + "\x00" + body + "\x00" + strconv.FormatInt(at.UnixMicro(), 10)
		}
		for _, x := range old {
			have[key(x.AuthorName, x.Body, x.CreatedAt.Time)] = true
		}
		for _, x := range list {
			k := key(x.AuthorName, x.Body, x.CreatedAt.Time)
			if have[k] {
				out.Existing++
				continue
			}
			have[k] = true
			if _, err := q.InsertImportedConvComment(ctx, x); err != nil {
				return err
			}
			out.Added++
		}
		return nil
	})
	if err != nil {
		a.failProp(w, err)
		return
	}
	if out.Added > 0 {
		a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "project.change.comments.import", ResourceKind: "project", ResourceID: p.ID.String(),
			IP: c.ip, Detail: map[string]any{"cambio": tx, "comentarios": out.Added, "origen": in.Origin, "permiso": string(authz.ProjectSettings)}}.By(c.actor))
	}
	ok(w, out)
}
