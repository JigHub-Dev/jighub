package api

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Las dos formas de cerrar que la web ofrece además de «cerrar» (docs/diseno/paridad-jh.md): «como resuelto por @N», cuando un
// cambio iba a cerrar el issue y se quedó en mención, y «sin esperar las pruebas», cuando un `fixes` espera un verde. En las dos
// el cierre queda atado al cambio: si se revierte, el issue se reabre. Van en PATCH .../issues/{n} con state=closed.

func canCloseFor(l issues.LandLink) bool {
	return l.Rel == "refs" && l.NotClosed != "" && !l.Hidden && l.RevertedBy == 0
}

func waitsGreen(l issues.LandLink) bool {
	return l.Rel == "fixes" && l.State == "pending" && l.RevertedBy == 0 && issues.EsperaVerde(l.CloseWhen)
}

// closeTie mira, antes de cambiar nada, si se puede cerrar como se pide y devuelve con qué. Sin pedir ninguna de las dos,
// devuelve nil y true.
func (a *API) closeTie(w http.ResponseWriter, r *http.Request, cp conv.Project, cur issues.Issue, n int, triage bool, in issueIn) (func(context.Context, conv.Actor) error, bool) {
	if in.ResolvedBy == nil && in.ResolvedByProject == "" && !in.WithoutTests {
		return nil, true
	}
	no := func(status int, code, msg string) (func(context.Context, conv.Actor) error, bool) {
		fail(w, status, code, msg)
		return nil, false
	}
	switch {
	case in.State == nil || *in.State != "closed":
		return no(http.StatusBadRequest, "invalid_request", "resolved_by y without_tests van con state: closed.")
	case in.ResolvedBy != nil && in.WithoutTests:
		return no(http.StatusBadRequest, "invalid_request", "Usa resolved_by o without_tests, no los dos.")
	case in.ResolvedBy == nil && in.ResolvedByProject != "":
		return no(http.StatusBadRequest, "invalid_request", "resolved_by_project va con resolved_by.")
	case in.DuplicateOf != nil || (in.StateReason != nil && *in.StateReason != issues.Resolved):
		return no(http.StatusBadRequest, "invalid_request", "resolved_by y without_tests cierran como resuelto: sin duplicate_of ni otro state_reason.")
	case !triage && cur.Locked: // D36, como en la web: quien lo abrió no podría reabrirlo
		return no(http.StatusForbidden, "locked", "La conversación está bloqueada: así lo cierra quien hace triaje.")
	case !cur.Open():
		return no(http.StatusConflict, "conflict", "El issue ya está cerrado. Para atar el cierre a un cambio, reábrelo antes (state: open).")
	}
	lands, err := a.iss.Issues.Lands(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return nil, false
	}
	if in.WithoutTests {
		if !slices.ContainsFunc(lands, waitsGreen) {
			return no(http.StatusConflict, "conflict", "Ningún cambio espera las pruebas para cerrar este issue: ciérralo sin without_tests.")
		}
		return func(ctx context.Context, actor conv.Actor) error {
			return a.iss.Issues.CloseWithoutTests(ctx, cp, n, actor)
		}, true
	}
	// Vale «proyecto» u «organización/proyecto»; el del propio issue es como no decirlo.
	tx, project := *in.ResolvedBy, in.ResolvedByProject[strings.LastIndex(in.ResolvedByProject, "/")+1:]
	if project == r.PathValue("project") {
		project = ""
	}
	k := slices.IndexFunc(lands, func(l issues.LandLink) bool { return canCloseFor(l) && l.Tx == tx && l.Project == project })
	if k < 0 {
		return no(http.StatusUnprocessableEntity, "invalid", "@"+strconv.FormatUint(tx, 10)+" no es un cambio con el que cerrar este issue: solo vale uno que su ficha diga que no lo cerró (en la API y el MCP, los de lands que traen not_closed).")
	}
	land := lands[k].ProjectID
	return func(ctx context.Context, actor conv.Actor) error {
		return a.iss.Issues.CloseForChange(ctx, cp, n, actor, land, tx)
	}, true
}
