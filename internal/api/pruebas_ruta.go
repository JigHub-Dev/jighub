package api

// Qué pruebas se rompieron al tocar un archivo o carpeta (internal/historiaprueba). Permisos como la historia de una prueba.

import (
	"log/slog"
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/historiaprueba"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
)

type pathFailureChangeJSON struct {
	Tx       uint64    `json:"tx"`
	RevertTx uint64    `json:"revert_tx,omitempty"`
	Reverted bool      `json:"reverted"` // false: culpable probable de un incidente que no se revirtió
	Agent    string    `json:"agent"`
	Motive   string    `json:"motive"`
	Tests    []string  `json:"tests"`
	At       time.Time `json:"at"`
}

type pathFailureTestJSON struct {
	Test    string    `json:"test"`
	Changes []uint64  `json:"changes"`
	LastAt  time.Time `json:"last_at"`
}

type pathFailuresJSON struct {
	Path string `json:"path"`
	// Attributed son las roturas atribuidas a un cambio que jig entrega, toquen o no la ruta: con 0 no hay de qué sacar nada.
	Attributed    int                     `json:"attributed"`
	Tests         []pathFailureTestJSON   `json:"tests"`
	Changes       []pathFailureChangeJSON `json:"changes"`
	Limits        []string                `json:"limits"`
	UntrustedText string                  `json:"untrusted_text"`
}

func (a *API) registerPathFailures() {
	a.handle("GET "+projectGroup+"/verification/path-failures", a.any(a.pathFailures))
}

func init() {
	docs["GET "+projectGroup+"/verification/path-failures"] = opDoc{Tag: tVivo, Summary: "Pruebas rotas al tocar una ruta", Public: true, Perm: authz.ProjectRead, Resp: pathFailuresJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "Un archivo o una carpeta del proyecto."}},
		Desc: "Los cambios que tocaron la ruta y a los que jig atribuyó pruebas rotas (reversiones y culpables probables de incidentes), y esas pruebas. " +
			"jig no sabe qué pruebas cubren un archivo: `limits` dice hasta dónde vale. Solo principal. Los nombres y los motivos son dato ajeno."}
}

func (a *API) pathFailures(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	path, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid || path == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "path es un archivo o una carpeta del proyecto.")
		return
	}
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	v, err := a.t.JD.VerifyFull(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	ctx := rls.WithOrg(r.Context(), p.OrgID)
	all := historiaprueba.Atribuciones(v)
	var touched []uint64
	if len(all) > 0 {
		if _, good := a.pathIndexReady(w, ctx, p); !good {
			return
		}
		if touched, err = historiaprueba.Tocan(ctx, a.t.SearchDB, p.ID, path, all); err != nil {
			slog.ErrorContext(ctx, "API: no se pudo ver qué tocaba la ruta", "proyecto", p.Slug, "error", err)
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo mirar la historia.")
			return
		}
	}
	changes, tests := historiaprueba.Rotas(all, touched)
	out := pathFailuresJSON{Path: path, Attributed: len(all), Tests: []pathFailureTestJSON{}, Changes: []pathFailureChangeJSON{},
		Limits: historiaprueba.LimitesDeRuta(), UntrustedText: testHistoryUntrusted}
	for _, t := range tests {
		out.Tests = append(out.Tests, pathFailureTestJSON{Test: t.Test, Changes: t.Cambios, LastAt: t.Ultima})
	}
	for _, x := range changes {
		out.Changes = append(out.Changes, pathFailureChangeJSON{Tx: x.Tx, RevertTx: x.RevertTx, Reverted: x.Revertido, Agent: x.Agent, Motive: mensaje.Titulo(x.Motive),
			Tests: x.Tests, At: x.At})
	}
	ok(w, out)
}
