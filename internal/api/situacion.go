package api

// La situación de la cuenta propia en un proyecto (web /{org}/{proyecto}/sancion): sus sanciones, el bloqueo de la organización y
// el código de conducta. Solo se lee, para que un agente sepa por qué no puede escribir. Apelar es de personas y va por la web.

import (
	"net/http"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
)

const standingRoute = "GET /api/v1/projects/{org}/{project}/my-standing"

type standingStepJSON struct {
	Step  string `json:"step"` // warning | limit | block
	Label string `json:"label"`
}

type standingAppealJSON struct {
	State      string `json:"state"` // open | accepted | rejected
	Text       string `json:"text"`
	Response   string `json:"response,omitempty"`
	ResolvedBy string `json:"resolved_by,omitempty"`
}

type standingSanctionJSON struct {
	Step      string              `json:"step"` // warning | limit | block
	Note      string              `json:"note,omitempty"`
	By        string              `json:"by,omitempty"`
	At        time.Time           `json:"at"`
	ExpiresAt *time.Time          `json:"expires_at,omitempty"`
	State     string              `json:"state"` // active | warning | expired | lifted
	Lifted    string              `json:"lift_reason,omitempty"`
	CanAppeal bool                `json:"can_appeal"`
	Appeal    *standingAppealJSON `json:"appeal,omitempty"`
}

type standingOrgBlockJSON struct {
	Reason string    `json:"reason"`
	By     string    `json:"by,omitempty"`
	At     time.Time `json:"at"`
}

type standingJSON struct {
	Steps     []standingStepJSON     `json:"conduct_steps"`
	Conduct   string                 `json:"conduct_note,omitempty"`
	Sanctions []standingSanctionJSON `json:"sanctions"`
	OrgBlock  *standingOrgBlockJSON  `json:"org_block,omitempty"`
	URL       string                 `json:"url"`
}

var (
	standingSteps   = map[string]string{community.StepWarn: "warning", community.StepLimit: "limit", community.StepBlock: "block"}
	standingAppeals = map[string]string{"abierta": "open", "aceptada": "accepted", "rechazada": "rejected"}
)

func (a *API) registerStanding() {
	a.handle(standingRoute, a.need(a.myStanding))
}

func init() {
	docs[standingRoute] = opDoc{Tag: tCommunity, Summary: "Tu situación en un proyecto: sanciones y bloqueo", Perm: authz.UserRead, Resp: standingJSON{},
		Desc: "Las sanciones de tu cuenta en el proyecto (las de tu responsable y sus agentes van juntas), la más nueva primero, el bloqueo de la organización si lo hay y los pasos que usa su código de conducta. `state` es `active`, `warning`, `expired` o `lifted`. Sirve para saber por qué no puedes escribir. Apelar es de personas y se hace en `url`. Pide además poder leer el proyecto."}
}

func (a *API) myStanding(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	ctx := r.Context()
	conduct, err := com.ConductOf(ctx, p.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	rows, err := com.SanctionsOf(ctx, p.ID, u)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	block, blocked, err := com.OrgBlockOf(ctx, org.ID, u)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := standingJSON{Steps: []standingStepJSON{}, Conduct: conduct.Note, Sanctions: []standingSanctionJSON{},
		URL: a.webURL("/" + org.Slug + "/" + p.Slug + "/sancion")}
	for _, k := range conduct.Steps {
		out.Steps = append(out.Steps, standingStepJSON{Step: standingSteps[k], Label: community.StepLabel(k)})
	}
	for _, x := range rows {
		j := standingSanctionJSON{Step: standingSteps[x.Level], Note: x.Note, By: x.By, At: x.At, ExpiresAt: x.Expires, State: "expired",
			Lifted: x.LiftReason, CanAppeal: u.Kind != "agent" && !x.Lifted && x.Appeal == nil}
		switch {
		case x.Lifted:
			j.State = "lifted"
		case x.Level == community.StepWarn:
			j.State = "warning"
		case x.Active:
			j.State = "active"
		}
		if ap := x.Appeal; ap != nil {
			j.Appeal = &standingAppealJSON{State: standingAppeals[ap.State], Text: ap.Body, Response: ap.Note, ResolvedBy: ap.ResolvedBy}
		}
		out.Sanctions = append(out.Sanctions, j)
	}
	if blocked {
		out.OrgBlock = &standingOrgBlockJSON{Reason: block.Reason, By: block.By, At: block.At}
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
