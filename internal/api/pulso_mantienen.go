package api

// GET …/maintainers: a quién preguntar por cada parte de un proyecto (community.AreaOwners).

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/notify"
)

func (a *API) registerAreas() {
	a.handle("GET "+projectGroup+"/maintainers", a.any(a.areaOwners))
}

func (a *API) areaOwners(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	ctx := r.Context()
	tree, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
	if err != nil {
		a.failJD(w, err)
		return
	}
	var file *codeowners.File
	b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, tree.Tx, "CODEOWNERS", maxOwnersFile)
	switch {
	case jigd.IsNotFound(err):
	case err != nil:
		a.failJD(w, err)
		return
	case int64(len(b)) < info.Size:
		file = codeowners.Unread(0, "pesa demasiado o llegó incompleto")
	default:
		file = codeowners.Parse(string(b))
	}
	serverError := func(err error) {
		slog.ErrorContext(ctx, "api: a quién preguntar", "proyecto", p.ID, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer quién mantiene cada parte.")
	}
	var who []uuid.UUID
	if a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) {
		if who, err = notify.Maintainers(authz.WithSession(ctx, nil), a.d.Q, a.d.Authz, p); err != nil {
			serverError(err)
			return
		}
	}
	out, err := com.AreaOwners(ctx, c.actor, p, tree.Tx, file, who)
	if err != nil {
		serverError(err)
		return
	}
	ok(w, out)
}
