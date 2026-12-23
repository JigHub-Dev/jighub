package api

// Seguir los resultados. Dos cosas:
//
// Pedir avisos de cobertura que baja y errores nuevos (internal/analysis/seguir.go). Cada cuenta apunta o quita la suya, y
// solo quien ve los resultados (project.land).
//
//	GET …/analysis/follow    si esta cuenta los pidió
//	PUT …/analysis/follow    {"follow": true|false}
//
// Y «?at=N&path=R» en …/analysis/findings: los resultados en las líneas que tienen en @N (udiff.KeptLines).

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/store"
	"jighub/internal/udiff"
)

// followTxs son los @N distintos cuyo contenido se compara como mucho en una petición.
const followTxs = 20

// analysisAt lee `?at=`; 0 si no viene. Va con `path` y sobre los informes vigentes.
func analysisAt(w http.ResponseWriter, q url.Values) (uint64, bool) {
	v := q.Get("at")
	if v == "" {
		return 0, true
	}
	at, err := strconv.ParseUint(strings.TrimPrefix(v, "@"), 10, 63)
	if err != nil || at == 0 || q.Get("path") == "" || q.Get("tx") != "" || q.Get("range") != "" {
		failDetails(w, http.StatusBadRequest, "invalid_request", "`at` es un @N, va con `path` y no se junta con `tx` ni `range`.",
			campoerr.Dato{Field: "at", Expected: "un @N, con path y sin tx ni range"})
		return 0, false
	}
	return at, true
}

// followFindings deja los resultados de path en las líneas que tienen en at: los de un informe sobre el mismo contenido, tal
// cual; de otro, solo los de líneas que siguen. El error es de jig: en at no está el archivo o no se pudo leer.
func (a *API) followFindings(ctx context.Context, p store.Project, path string, at uint64, list []analysis.Finding) ([]analysis.Finding, error) {
	now, _, err := a.t.JD.ReadFile(ctx, p.JigdProject, at, path, maxFileBytes)
	if err != nil {
		return nil, err
	}
	type other struct {
		same bool
		at   []int32
	}
	seen := map[uint64]other{}
	var out []analysis.Finding
	for _, f := range list {
		o, ok := seen[f.Tx]
		switch {
		case f.Tx == at:
			o = other{same: true}
		case !ok && len(seen) < followTxs:
			if before, _, err := a.t.JD.ReadFile(ctx, p.JigdProject, f.Tx, path, maxFileBytes); err == nil {
				if o.same = bytes.Equal(before, now); !o.same {
					o.at, _ = udiff.KeptLines(ctx, string(before), string(now))
				}
			}
			seen[f.Tx] = o
		}
		if !o.same {
			line, end, moved := udiff.Moved(o.at, f.Line, f.EndLine)
			if !moved {
				continue
			}
			f.Line, f.EndLine = line, end
		}
		out = append(out, f)
	}
	return out, nil
}

type analysisFollowJSON struct {
	Follow bool `json:"follow"`
}

func (a *API) registerAnalysisFollow() {
	b := projectGroup + "/analysis/follow"
	a.handle("GET "+b, a.need(a.analysisFollow))
	a.handle("PUT "+b, a.need(a.analysisFollowPut))
}

func (a *API) analysisFollow(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	on, err := a.t.Analysis.Following(r.Context(), p.ID, c.actor.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	ok(w, analysisFollowJSON{Follow: on})
}

func (a *API) analysisFollowPut(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	var in analysisFollowJSON
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.t.Analysis.Follow(r.Context(), p.ID, c.actor.ID, in.Follow); err != nil {
		failAnalysis(w, err)
		return
	}
	ok(w, in)
}
