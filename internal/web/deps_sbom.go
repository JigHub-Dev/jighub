package web

// El SBOM (docs/diseno/DEPENDENCIAS.md). Sin «en» ni «version», la lista ya calculada del tronco principal. Con uno, la de ese
// @N, leída de jig al pedirlo (internal/deps/snapshot.go): como lee archivos, pide sesión aunque el proyecto sea público.

import (
	"bytes"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/releases"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// depsSnapshotMemory: los archivos leídos (deps.MaxSnapshotBytes), sus paquetes y el documento.
const depsSnapshotMemory = 96 << 20

func relSBOMHref(projBase, tag, format string) string {
	return projBase + "/dependencias/sbom?version=" + url.QueryEscape(tag) + "&formato=" + format
}

func (s *Server) depsSBOM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	q := r.URL.Query()
	format := q.Get("formato")
	if format != deps.SPDX && format != deps.CycloneDX {
		s.notFound(w, r)
		return
	}
	raw, tag := strings.TrimPrefix(strings.TrimSpace(q.Get("en")), "@"), q.Get("version")
	if raw == "" && tag == "" {
		r, release, ok := s.depsRoom(w, r)
		if !ok {
			return
		}
		defer release()
		var out bytes.Buffer
		if err := s.deps.SBOM(r.Context(), &out, ref.Project, ref.Org.Slug+"/"+ref.Project.Slug, format); err != nil {
			s.depsSBOMFail(w, r, ref, err)
			return
		}
		depsSendSBOM(w, deps.SBOMFile(ref.Project.Slug, format), out.Bytes())
		return
	}
	if u == nil {
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	if s.jd == nil || (raw != "" && tag != "") {
		s.notFound(w, r)
		return
	}
	var tx uint64
	var trunk, suffix string
	if tag != "" {
		if s.rels == nil {
			s.notFound(w, r)
			return
		}
		rel, err := s.rels.Get(r.Context(), ref.Project.ID, tag)
		if errors.Is(err, releases.ErrNotFound) || (err == nil && rel.Draft && !s.can(r.Context(), u, authz.ProjectLand, ref)) {
			s.notFound(w, r)
			return
		}
		if err != nil {
			s.depsSBOMFail(w, r, ref, err)
			return
		}
		tx, trunk, suffix = rel.Tx, rel.Trunk, rel.Tag
	} else {
		n, err := strconv.ParseUint(raw, 10, 63)
		if err != nil || n == 0 {
			s.notFound(w, r)
			return
		}
		tx, suffix = n, raw
	}
	held, release, err := tope.Heavy.Reserve(r.Context(), capped(depsSnapshotMemory))
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			mem.SetHeader(w.Header())
			s.fail(w, r, mem.Status(), "No pudimos armar el SBOM", mem.UserMessage())
		}
		return
	}
	defer release()
	ctx := rls.WithOrg(held, ref.Project.OrgID)
	snap, err := s.deps.Snapshot(ctx, s.jd, ref.Project, trunk, tx)
	if errors.Is(err, deps.ErrNoChange) {
		s.fail(w, r, http.StatusNotFound, "Ese @N no está", "No está en el índice del proyecto. Comprueba el número.")
		return
	}
	var out bytes.Buffer
	if err == nil {
		err = snap.WriteSBOM(&out, ref.Org.Slug+"/"+ref.Project.Slug, format, time.Now())
	}
	if err != nil {
		s.depsSBOMFail(w, r, ref, err)
		return
	}
	depsSendSBOM(w, deps.SBOMFile(ref.Project.Slug+"-"+suffix, format), out.Bytes())
}

func (s *Server) depsSBOMFail(w http.ResponseWriter, r *http.Request, ref ProjectRef, err error) {
	slog.ErrorContext(r.Context(), "dependencias: no se pudo armar el SBOM", "proyecto", ref.Project.Slug, "error", err)
	s.fail(w, r, http.StatusInternalServerError, "No pudimos armar el SBOM", "No se pudieron leer las dependencias. Vuelve a intentarlo en unos segundos.")
}

func depsSendSBOM(w http.ResponseWriter, file string, data []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": strings.ReplaceAll(file, "/", "-")}))
	w.Header().Set("Cache-Control", "private, no-store")
	_, _ = w.Write(data)
}
