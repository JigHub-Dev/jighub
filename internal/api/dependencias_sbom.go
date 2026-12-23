package api

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
)

// GET …/dependencies/sbom. Sin change ni release, la lista ya calculada del tronco principal. Con uno, la de ese @N, leída de
// jig al pedirlo (internal/deps/snapshot.go): como lee archivos, pide credencial aunque el proyecto sea público.

// depsSnapshotMemory: los archivos leídos (deps.MaxSnapshotBytes), sus paquetes y el documento.
const depsSnapshotMemory = 96 << 20

func (a *API) depsSBOM(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	q := r.URL.Query()
	format := q.Get("format")
	if format == "" {
		format = deps.SPDX
	}
	if format != deps.SPDX && format != deps.CycloneDX {
		failDeps(w, deps.ErrFormat)
		return
	}
	name := org.Slug + "/" + p.Slug
	rawChange, tag := strings.TrimPrefix(q.Get("change"), "@"), q.Get("release")
	var out bytes.Buffer
	if rawChange == "" && tag == "" {
		r, good = a.heavy(w, r, depsAPIMemory)
		if !good {
			return
		}
		if err := a.t.Deps.SBOM(r.Context(), &out, p, name, format); err != nil {
			failDeps(w, err)
			return
		}
		_, _ = w.Write(out.Bytes())
		return
	}
	if c.actor.IsAnonymous() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "El SBOM de un @N o de una versión pide un token.")
		return
	}
	if rawChange != "" && tag != "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Di change o release, uno solo.")
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return
	}
	var tx uint64
	var trunk string
	if tag != "" {
		if a.rel.Rels == nil {
			fail(w, http.StatusNotFound, "not_found", "No existe esa versión.")
			return
		}
		rel, good := a.relNamed(w, r, c, p, tag) // un borrador, solo quien puede entrar cambios
		if !good {
			return
		}
		tx, trunk = rel.Tx, rel.Trunk
	} else {
		n, err := strconv.ParseUint(rawChange, 10, 63)
		if err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "invalid_request", "change es un número de cambio (12 o @12).")
			return
		}
		tx = n
	}
	r, good = a.heavy(w, r, depsSnapshotMemory)
	if !good {
		return
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	snap, err := a.t.Deps.Snapshot(ctx, a.t.JD, p, trunk, tx)
	if errors.Is(err, deps.ErrNoChange) {
		fail(w, http.StatusNotFound, "not_found", "Ese @N no está en el índice del proyecto.")
		return
	}
	if err != nil {
		failDeps(w, err)
		return
	}
	if err := snap.WriteSBOM(&out, name, format, time.Now()); err != nil {
		failDeps(w, err)
		return
	}
	_, _ = w.Write(out.Bytes())
}
