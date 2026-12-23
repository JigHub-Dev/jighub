package api

import (
	"net/http"

	"jighub/internal/authz"
)

type relWithdrawIn struct {
	Reason string `json:"reason"`
}

func init() {
	docs["PUT "+projectGroup+"/releases/{tag}/withdrawn"] = opDoc{Tag: tVers, Summary: "Retirar una versión publicada", Perm: authz.ProjectLand, Body: relWithdrawIn{}, Resp: releaseJSON{},
		Desc: "`reason` es obligatorio (500 caracteres). No se borra: se sigue bajando por su etiqueta, con `withdrawn_at` y `withdrawn_reason`; deja de ser `latest` y no cuenta en `…/changes/{tx}/releases`. Con un nombre protegido, solo quien mantiene."}
	docs["DELETE "+projectGroup+"/releases/{tag}/withdrawn"] = opDoc{Tag: tVers, Summary: "Volver a ofrecer una versión retirada", Perm: authz.ProjectLand, Resp: releaseJSON{},
		Desc: "Solo una persona: un agente puede retirar, no volver a ofrecer (403)."}
}

// relWithdraw retira una versión publicada (releases/retirar.go).
func (a *API) relWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in relWithdrawIn
	if !decodeBody(w, r, &in) {
		return
	}
	if c, p, good = a.stillMay(w, r, c, p, authz.ProjectLand); !good { // recibir el cuerpo puede tardar
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	rel, err := a.rel.Rels.Withdraw(ctx, p, who, r.PathValue("tag"), in.Reason)
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.withdraw", rel.Tag)
	ok(w, a.relDetail(ctx, a.base(org, p), p, rel))
}

// relRestore vuelve a ofrecer una versión retirada.
func (a *API) relRestore(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "release", r.PathValue("tag")) || !a.gateBlocked(w, r, c, p) {
		return
	}
	ctx := r.Context()
	who, err := a.trunkActor(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	rel, err := a.rel.Rels.Restore(ctx, p, who, r.PathValue("tag"))
	if err != nil {
		a.failRel(w, err)
		return
	}
	a.relAudit(ctx, c, p, "release.restore", rel.Tag)
	ok(w, a.relDetail(ctx, a.base(org, p), p, rel))
}
