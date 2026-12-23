package api

// Integridad de la instalación: GET /api/v1/instance/integrity (internal/integridad). Lleva identificadores, no nombres.

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/integridad"
)

func (a *API) registerIntegrity() {
	a.handle("GET /api/v1/instance/integrity", a.need(a.instanceIntegrity))
	a.handle("POST /api/v1/instance/integrity", a.need(a.instanceIntegrityStart)) // integridad_fondo.go
	a.handle("GET /api/v1/instance/integrity/last", a.need(a.instanceIntegrityLast))
}

// SetIntegrity conecta la comprobación; sin ella la ruta contesta 503.
func (a *API) SetIntegrity(f func(context.Context) integridad.Informe) { a.integrity = f }

type integrityProblemJSON struct {
	ID      string `json:"id"`
	Problem string `json:"problem"`
}

type integrityGroupJSON struct {
	Key      string                 `json:"key"`
	Name     string                 `json:"name"`
	Total    int                    `json:"total"`
	Good     int                    `json:"good"`
	Bad      int                    `json:"bad"`
	Warnings int                    `json:"warnings"`
	Remedy   string                 `json:"remedy,omitempty"`
	Error    string                 `json:"error,omitempty"`
	Problems []integrityProblemJSON `json:"problems"`
}

type integrityJSON struct {
	OK       bool                 `json:"ok"`
	Complete bool                 `json:"complete"`
	Groups   []integrityGroupJSON `json:"groups"`
}

func (a *API) instanceIntegrity(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "integrity")
		return
	}
	if a.integrity == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no comprueba su integridad por la API.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	ok(w, integrityReport(a.integrity(ctx)))
}

func integrityReport(inf integridad.Informe) integrityJSON {
	out := integrityJSON{OK: inf.OK, Complete: inf.Complete, Groups: []integrityGroupJSON{}}
	for _, g := range inf.Groups {
		problems := []integrityProblemJSON{}
		for _, p := range g.Problems {
			id := ""
			if p.ID != uuid.Nil { // lo que sobra puede no tener ninguno
				id = p.ID.String()
			}
			problems = append(problems, integrityProblemJSON{ID: id, Problem: p.Problem})
		}
		out.Groups = append(out.Groups, integrityGroupJSON{Key: g.Key, Name: g.Name, Total: g.Total, Good: g.Good, Bad: g.Bad, Warnings: g.Warn,
			Remedy: g.Remedy, Error: g.Error, Problems: problems})
	}
	return out
}
