package api

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/proposals"
)

// propMissing es GET …/proposals/{n}/missing: lo que falta para unir, para quien llama (proposals.ToMerge).
func (a *API) propMissing(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	var checks []proposals.Check
	if pr.State == proposals.StateOpen {
		var err error
		if checks, err = a.prop.Props.Checks(r.Context(), p, pr); err != nil {
			a.failProp(w, err)
			return
		}
	}
	who := proposals.Asker{Member: a.member(r.Context(), c, p)}
	if !c.actor.IsAnonymous() {
		u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		who.User, who.CanLand = u, a.can(r.Context(), c, authz.ProjectLand, p)
	}
	if a.gate != nil {
		v := a.gate.SoloRecibeVeto(r.Context(), p) // va para todos: nadie podrá unirla
		if v == nil && who.CanLand {
			v = a.gate.PuedeEntrar(r.Context(), c.actor, p)
		}
		if v != nil {
			who.Gate = v.Motivo
		}
	}
	out, err := a.prop.Props.ToMerge(r.Context(), p, pr, who, checks)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out = out.In(a.accountLanguage(r, c))
	if !c.actor.IsAnonymous() {
		if o := a.originOf(r, c, p, pr); o != nil {
			out.NewVersionCommand = o.NextVersion
		}
	}
	ok(w, out)
}
