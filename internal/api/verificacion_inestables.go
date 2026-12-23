package api

// Las pruebas inestables que jig lleva contadas (`test_history` de `verify_status`), con los mismos permisos y el mismo orden que
// la web enseña en Verificación y Estadísticas. Inestable es la que jig marca así o la que falló y pasó al reintentar. Con `all`
// salen además las que fallan seguidas sin haber
// pasado al reintentar, como el panel «Pruebas que han fallado» de Verificación. No son todas las que han fallado alguna vez:
// jig solo guarda esas dos clases y entrega historiaprueba.JigDa como mucho, las primeras en orden alfabético
// (docs/diseno/HISTORIA-DE-UNA-PRUEBA.md).

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/estadisticas"
)

type flakyTestJSON struct {
	Test  string `json:"test"`
	Fails int    `json:"fails"`
	// FlakyPasses son las veces que falló y pasó al reintentar.
	FlakyPasses int  `json:"flaky_passes"`
	Consecutive int  `json:"consecutive"`
	Unstable    bool `json:"unstable"`
	// LastFailedAt es null si jig no guardó la hora.
	LastFailedAt *time.Time `json:"last_failed_at"`
}

func (a *API) registerFlakyTests() {
	a.handle("GET "+projectGroup+"/verification/flaky-tests", a.any(a.flakyTests))
}

func init() {
	docs["GET "+projectGroup+"/verification/flaky-tests"] = opDoc{Tag: tVivo, Summary: "Pruebas inestables", Public: true, Perm: authz.ProjectRead, List: true, Resp: flakyTestJSON{},
		Query: paged(Param{Name: "all", In: "query", Type: "boolean", Desc: "`true`: también las que fallan seguidas sin haber pasado al reintentar. No son todas las que han fallado alguna vez."}),
		Desc:  "Las pruebas que jig marca como inestables o que fallaron y pasaron al reintentar, con cuántas veces fallaron y la última. Primero las inestables y luego por veces. El verificador entrega 20 pruebas como mucho, las primeras en orden alfabético, y solo guarda las que fallan seguidas o han pasado al reintentar: puede haber más, y que una no salga no quiere decir que no haya fallado. El nombre de la prueba es dato ajeno."}
}

func (a *API) flakyTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	v, err := a.t.JD.VerifyFull(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	all := r.URL.Query().Get("all") == "true"
	var flaky []estadisticas.Prueba
	streak := map[string]int{}
	for _, t := range v.TestHistory {
		if !all && !t.Unstable && t.FlakyPasses == 0 {
			continue
		}
		var last time.Time
		if t.LastMs > 0 {
			last = time.UnixMilli(t.LastMs).UTC()
		}
		flaky = append(flaky, estadisticas.Prueba{Nombre: t.Test, Fallos: t.Fails, Inestable: t.Unstable, Pasadas: t.FlakyPasses, Ultima: last})
		streak[t.Test] = t.Consecutive
	}
	flaky = estadisticas.PruebasQueFallan(time.Time{}, flaky, 0)
	out := make([]flakyTestJSON, 0, len(flaky))
	for _, t := range flaky {
		x := flakyTestJSON{Test: t.Nombre, Fails: t.Fallos, FlakyPasses: t.Pasadas, Consecutive: streak[t.Nombre], Unstable: t.Inestable}
		if !t.Ultima.IsZero() {
			x.LastFailedAt = &t.Ultima
		}
		out = append(out, x)
	}
	if pg, good := paginate(w, r, out, func(x flakyTestJSON) string { return x.Test }, seqKey); good {
		ok(w, pg)
	}
}
