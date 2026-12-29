package api

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/rls"
)

// `ref` en GET /api/v1/search/code: buscar en un @N o marcador de un proyecto, como la web (`en=`), o en `tronco@N` /
// `tronco@tip` de otro tronco. El @N se resuelve solo si el token puede leer el proyecto; si no, la búsqueda contesta igual que
// si el proyecto no existiera.

// searchRef traduce ref al @N del único proyecto de la consulta, y a su tronco si no es principal. tx 0 con ok dice que no hay
// proyecto donde resolverlo. Si ok es falso, ya contestó.
func (a *API) searchRef(w http.ResponseWriter, r *http.Request, c caller, raw, ref string) (trunk string, tx uint64, ok bool) {
	_, rng := codesearch.SplitRange(strings.TrimSpace(raw))
	if rng.Project == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "ref solo vale con proyecto:organización/nombre en la consulta: cada proyecto tiene sus propios @N.")
		return "", 0, false
	}
	targets, _, err := codesearch.Targets(r.Context(), a.d.Authz, a.d.Q, c.actor, rng, 1)
	if err != nil {
		a.failCodeSearch(w, r, err)
		return "", 0, false
	}
	if len(targets) == 0 {
		return "", 0, true
	}
	p := targets[0].Project
	if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // la búsqueda dirá que no está enlazado
		return "", 0, true
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	trunk, ref = splitTrunkRef(ref)
	if trunk != "" {
		tx, ok = a.trunkPoint(w, ctx, p.JigdProject, trunk, ref)
		return trunk, tx, ok
	}
	root, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
	if err != nil {
		a.failJD(w, err)
		return "", 0, false
	}
	name := strings.ToLower(strings.TrimPrefix(ref, "@"))
	if name == "tip" || name == "punta" {
		return "", root.Tx, true
	}
	if n, err := strconv.ParseUint(name, 10, 64); err == nil {
		if n == 0 || n > root.Tx {
			fail(w, http.StatusUnprocessableEntity, "invalid_query", "Ese @N no existe: el tronco va en @"+strconv.FormatUint(root.Tx, 10)+".")
			return "", 0, false
		}
		return "", n, true
	}
	if a.rel.Trunks != nil && a.rel.Principal != nil {
		markers, err := a.markers(ctx, p)
		if err != nil {
			a.failTrunk(w, err)
			return "", 0, false
		}
		for _, m := range markers {
			if m.Name == name && m.Tx > 0 {
				return "", m.Tx, true
			}
		}
	}
	fail(w, http.StatusUnprocessableEntity, "invalid_query", "No hay un marcador con ese nombre: ref es un @N, un marcador (verde), punta o tronco@N.")
	return "", 0, false
}

// splitTrunkRef parte «tronco@N»: trunk "" es principal, y entonces at es lo que queda por resolver («principal@35» es 35).
func splitTrunkRef(ref string) (trunk, at string) {
	i := strings.LastIndex(ref, "@")
	switch {
	case i <= 0:
		return "", ref
	case ref[:i] == jigd.Principal:
		return "", ref[i+1:]
	}
	return ref[:i], ref[i+1:]
}

// trunkPoint resuelve at (un número, tip o punta) en un tronco que no es principal. Si ok es falso, ya contestó.
func (a *API) trunkPoint(w http.ResponseWriter, ctx context.Context, project, trunk, at string) (uint64, bool) {
	list, err := a.t.JD.Trunks(jigd.WithTrunk(ctx, ""), project)
	if err != nil {
		a.failJD(w, err)
		return 0, false
	}
	t, found := list.Find(trunk)
	if !found {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "No hay un tronco con ese nombre.")
		return 0, false
	}
	if at = strings.ToLower(at); at == "tip" || at == "punta" {
		return t.Tip, true
	}
	n, err := strconv.ParseUint(at, 10, 64)
	if err != nil || n == 0 || n > t.Tip {
		fail(w, http.StatusUnprocessableEntity, "invalid_query", "Ese @N no existe en ese tronco: va en @"+strconv.FormatUint(t.Tip, 10)+".")
		return 0, false
	}
	return n, true
}
