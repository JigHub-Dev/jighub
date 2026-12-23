package api

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
)

// GET /api/v1/orgs/{org}/dependency-usage?name=: en qué proyectos de la organización está un paquete, según sus archivos de
// bloqueo (internal/deps/uses.go). Solo se miran los que quien llama puede leer (project.read, con el alcance del token): de los
// demás no sale ni se cuenta nada.

func depUseKey(d depDependentJSON) string {
	sum := sha256.Sum256([]byte(d.Project + "\x00" + d.Ecosystem + "\x00" + d.Name + "\x00" + d.Version + "\x00" + d.File))
	return hex.EncodeToString(sum[:16])
}

func (a *API) orgDepsUsage(w http.ResponseWriter, r *http.Request, c caller) {
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	if a.t.Deps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return
	}
	q := r.URL.Query()
	name := strings.TrimSpace(q.Get("name"))
	if name == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Di qué paquete en `name`.")
		return
	}
	names := map[uuid.UUID]string{}
	var ids []uuid.UUID
	omitted := false
	for _, ref := range refs {
		if ref.Project.JigdUnlinkedName != nil || !a.can(r.Context(), c, authz.ProjectRead, ref.Project) {
			continue
		}
		if len(ids) >= deps.MaxOrgProjects {
			omitted = true
			break
		}
		ids = append(ids, ref.Project.ID)
		names[ref.Project.ID] = org.Slug + "/" + ref.Project.Slug
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	list, more, err := a.t.Deps.Uses(rls.WithOrg(r.Context(), org.ID), ids, q.Get("ecosystem"), name, q.Get("version"), deps.MaxUses)
	if err != nil {
		failDeps(w, err)
		return
	}
	if more || omitted {
		w.Header().Set("Jighub-Partial", "usage")
	}
	out := make([]depDependentJSON, 0, len(list))
	for _, d := range list {
		out = append(out, depDependentJSON{Project: names[d.Project], Ecosystem: d.Ecosystem, Name: d.Name, Version: d.Version,
			File: d.Path, Direct: d.Direct, Dev: d.Dev})
	}
	if pg, good := paginate(w, r, out, depUseKey, seqKey); good {
		ok(w, pg)
	}
}
