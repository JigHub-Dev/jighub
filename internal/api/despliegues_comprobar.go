package api

// GET …/environments/{name}/check?tx=N (o release=v1.0): qué pasaría al pedir @N ahí, sin pedir nada.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
)

type deployCheckJSON struct {
	Environment string     `json:"environment"`
	Tx          uint64     `json:"tx"`
	Accepted    bool       `json:"accepted"` // el pedido se admitiría
	Refused     []string   `json:"refused"`
	Approvals   int        `json:"approvals_required"`
	Waiting     string     `json:"waiting,omitempty"`
	ReadyAt     *time.Time `json:"ready_at,omitempty"`
	Retires     bool       `json:"retires"`
}

func (a *API) envCheck(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	raw, in := r.URL.Query().Get("tx"), deploymentIn{Release: r.URL.Query().Get("release")}
	if in.Release != "" {
		in.Tx, _ = strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
		if !a.releaseTx(w, r, c, p, &in) {
			return
		}
		raw = strconv.FormatUint(in.Tx, 10)
	}
	tx, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
	if err != nil || tx == 0 {
		failDetails(w, http.StatusUnprocessableEntity, "invalid_request", "`tx` es un @N del tronco principal.", campoerr.Dato{Field: "tx", Expected: "un @N del tronco principal", Min: 1})
		return
	}
	a.landExists(r.Context(), p, tx) // como al pedirlo: un @N recién entrado vale
	got, err := a.dep.Deployments.Check(r.Context(), p, a.depWho(c), r.PathValue("name"), tx)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	out := deployCheckJSON{Environment: got.Environment, Tx: got.Tx, Accepted: len(got.Refused) == 0, Refused: got.Refused,
		Approvals: got.Approvals, Waiting: got.Waiting, Retires: got.Retires}
	if !got.ReadyAt.IsZero() {
		at := got.ReadyAt.UTC()
		out.ReadyAt = &at
	}
	ok(w, out)
}
