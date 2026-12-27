package api

// `GET …/changes/{tx}/weakened-tests`: las pruebas que un @N dejó más flojas (internal/debilitadas), para que un agente lo sepa
// sin abrir la web. Lo puede pedir quien puede leer el diff; el texto llega ya tapado. No bloquea nada.

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/debilitadas"
)

type weakenedTestJSON struct {
	// Kind: borrada | saltada | menos (comprobaciones) | casos | sola (corre sola y apaga las demás de su archivo)
	Kind string `json:"kind"`
	Path string `json:"path"`
	Test string `json:"test"`
	// Line es la del archivo de después (0 si se borró) y LineBefore la del de antes.
	Line       int `json:"line"`
	LineBefore int `json:"line_before"`
	// Before y After: cuántas comprobaciones o casos había y quedan.
	Before int `json:"before"`
	After  int `json:"after"`
}

type weakenedTestsJSON struct {
	Warnings []weakenedTestJSON `json:"warnings"`
	// NewTests son las pruebas que el cambio añade: pueden ocupar el sitio de las quitadas.
	NewTests int `json:"new_tests"`
}

func (a *API) changeWeakenedTests(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, diffMemory); !good {
		return
	}
	res, err := debilitadas.DeCambio(r.Context(), a.t.JD, p.JigdProject, tx, nil)
	if err != nil {
		if !a.failBeyondTip(w, r, p, tx, err) {
			a.failJD(w, err)
		}
		return
	}
	out := weakenedTestsJSON{Warnings: make([]weakenedTestJSON, 0, len(res.Avisos)), NewTests: res.Nuevas}
	for _, x := range res.Avisos {
		out.Warnings = append(out.Warnings, weakenedTestJSON{Kind: x.Clase, Path: x.Ruta, Test: x.Prueba,
			Line: x.Linea, LineBefore: x.LineaAntes, Before: x.Antes, After: x.Despues})
	}
	okDiff(w, out)
}

func init() {
	docs["GET "+projectGroup+"/changes/{tx}/weakened-tests"] = opDoc{Tag: tTronco, Summary: "Pruebas debilitadas por un cambio", Public: true, Perm: authz.ProjectRead, Resp: weakenedTestsJSON{}, Query: []Param{pReadTrunk},
		Desc: "Qué pruebas dejó más flojas un `@N`, con reglas fijas y sin modelos: `kind` es `borrada`, `saltada`, `menos` (hace menos comprobaciones), `casos` (prueba menos casos) o `sola` (corre sola y apaga las demás de su archivo). `line` es la del archivo de después (0 si se borró), `line_before` la de antes, y `before` y `after` cuentan comprobaciones o casos. `new_tests` son las pruebas que el cambio añade. Una prueba movida o renombrada no cuenta como borrada. Es un aviso: no bloquea nada."}
}
