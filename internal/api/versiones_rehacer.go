package api

import (
	"context"
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// Rehacer los archivos generados de una versión (la regla es releases.Rebuild, la del botón de la web) y dejar en la auditoría
// quién creó, publicó, editó, borró o rehízo una versión con un token.

const relRebuildRoute = "POST /api/v1/projects/{org}/{project}/releases/{tag}/rebuild"

func init() {
	docs[relRebuildRoute] = opDoc{Tag: tVers, Summary: "Rehacer los archivos de una versión", Perm: authz.ProjectLand, Resp: releaseJSON{},
		Desc: "Vuelve a preparar los tar.gz y zip de una versión publicada que fallaron o se perdieron; los que están bien no se tocan. Un borrador no tiene archivos generados."}
}

func (a *API) relRebuild(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	rel, good := a.relOf(w, r, c, p)
	if !good {
		return
	}
	ctx := r.Context()
	if err := a.rel.Rels.Rebuild(ctx, p, rel, a.rel.Mtime(ctx, p, rel.Tx)); err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.rebuild", rel.Tag)
	ok(w, a.relDetail(ctx, a.base(org, p), p, rel))
}

// relAudit anota lo que un token hizo con una versión, con la cuenta y el token.
func (a *API) relAudit(ctx context.Context, c caller, p store.Project, action, tag string) {
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(),
		Detail: map[string]any{"version": tag, "origen": "api"}, IP: c.ip}.By(c.actor))
}
