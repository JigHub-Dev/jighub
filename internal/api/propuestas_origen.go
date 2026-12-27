package api

// Proponer desde un derivado por la API (y por lo que va sobre ella: MCP y jh). Los permisos y la confirmación de lo privado los
// decide proposals (origen.go), igual que en la web; aquí solo se añade el SSO de la organización del derivado, que las puertas
// de la ruta no miran porque la dirección nombra la del original.

import (
	"context"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/proposals"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type propSourceIn struct {
	Project string `json:"project"`         // el derivado, «organización/proyecto»
	Trunk   string `json:"trunk,omitempty"` // un tronco del derivado; sin él, `principal`
	// From y To son el rango de `@N` del derivado. Sin From sale del corte del derivado, del nacimiento del tronco o de la
	// versión anterior; sin To, de la punta.
	From *uint64 `json:"from,omitempty"`
	To   *uint64 `json:"to,omitempty"`
	// ConfirmPrivate dice que sabes que quien lea la propuesta verá esos cambios de un derivado que no es público.
	ConfirmPrivate bool `json:"confirm_private,omitempty"`
}

type propSourceJSON struct {
	Source      string `json:"source"`      // el derivado: `source.project` al proponer
	Destination string `json:"destination"` // el original, donde se abre la propuesta
	JigProject  string `json:"jig_project"`
	Trunk       string `json:"trunk,omitempty"`
	From        uint64 `json:"from"`
	To          uint64 `json:"to"`
	// ConfirmPrivate: proponer desde él exige `source.confirm_private`.
	ConfirmPrivate bool `json:"confirm_private"`
}

type propSourcesJSON struct {
	Sources []propSourceJSON `json:"sources"`
}

// ssoShuts dice si la organización deja fuera a este token.
func (a *API) ssoShuts(r *http.Request, c caller, org uuid.UUID) (bool, error) {
	if c.token == nil {
		return false, nil
	}
	return a.d.Authz.SSOShutsToken(rls.WithOrg(r.Context(), org), c.actor, org)
}

// fromDerived pone en `in` el origen que pide `source`. Con false ya respondió.
func (a *API) fromDerived(w http.ResponseWriter, r *http.Request, c caller, p store.Project, u store.User, src *propSourceIn, prev *proposals.Source, in *proposals.Input) bool {
	if src == nil {
		return true
	}
	if len(in.Files) > 0 || in.Patch != "" {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Con `source` el cambio sale del derivado: no mandes `files` ni `patch`.", campoerr.Dato{Field: "source", Expected: "source sin files ni patch"})
		return false
	}
	fp, found := a.prop.Props.FindDerived(r.Context(), src.Project)
	if !found {
		a.failProp(w, proposals.ErrNoSource)
		return false
	}
	got, err := a.prop.Props.ResolveSource(r.Context(), p, u, proposals.SourceAsk{Project: fp, Trunk: src.Trunk, From: src.From, To: src.To, Consent: src.ConfirmPrivate}, prev)
	if err != nil {
		a.failProp(w, err)
		return false
	}
	// Después de saber que puede leerlo: antes, decir «falta SSO» revelaría que ese derivado existe.
	if fp.Visibility != authz.VisPublic {
		shut, err := a.ssoShuts(r, c, fp.OrgID)
		var org store.Organization
		if err == nil && shut {
			org, err = a.d.Q.GetOrg(rls.WithOrg(r.Context(), fp.OrgID), fp.OrgID)
		}
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la política de la organización.")
			return false
		}
		if shut {
			fail(w, http.StatusForbidden, "sso_required", ssoNeeded(a.d.BaseURL, org.Slug))
			return false
		}
	}
	in.Source = got
	return true
}

// originOf es de dónde salió pr, para quien puede leerlo con el SSO de su organización.
func (a *API) originOf(r *http.Request, c caller, p store.Project, pr proposals.Proposal) *proposals.Origin {
	if pr.Source == nil {
		return nil
	}
	var u *store.User
	if !c.actor.IsAnonymous() {
		if found, err := a.d.Q.GetUser(r.Context(), c.actor.ID); err == nil {
			u = &found
		}
	}
	return a.prop.Props.OriginOf(r.Context(), p, pr, u, func(ctx context.Context, act authz.Action, d store.Project) bool {
		if !a.can(ctx, c, act, d) {
			return false
		}
		if d.Visibility == authz.VisPublic {
			return true
		}
		shut, err := a.ssoShuts(r, c, d.OrgID)
		return err == nil && !shut
	})
}

// originMoved solo dice algo a quien puede leer p y traer a la copia de la que salió pr, con el SSO de la organización de esta.
func (a *API) originMoved(r *http.Request, c caller, p store.Project, pr proposals.Proposal, checks []proposals.Check) *originMovedJSON {
	if c.actor.IsAnonymous() {
		return nil
	}
	m := a.prop.Props.OriginMoved(r.Context(), p, pr, checks, a.pullMay(c))
	if m == nil {
		return nil
	}
	if m.Derived.Visibility != authz.VisPublic {
		if shut, err := a.ssoShuts(r, c, m.Derived.OrgID); err != nil || shut {
			return nil
		}
	}
	return &originMovedJSON{Derived: m.Path(), Behind: m.Behind, Paths: m.Paths}
}

func (a *API) propSources(w http.ResponseWriter, r *http.Request, c caller) {
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	q := r.URL.Query()
	ask := proposals.SourceQuery{JigProject: q.Get("jig_project"), Derived: q.Get("source"), Trunk: q.Get("trunk")}
	if text := q.Get("proposal"); text != "" {
		if ask.Proposal, err = strconv.Atoi(text); err != nil || ask.Proposal < 1 {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "`proposal` es el número de una propuesta.", campoerr.Dato{Field: "proposal", Expected: "el número de una propuesta", Min: 1})
			return
		}
	}
	found, err := a.prop.Props.Sources(r.Context(), u, ask)
	if err != nil {
		a.failProp(w, err)
		return
	}
	out := propSourcesJSON{Sources: []propSourceJSON{}}
next:
	for _, o := range found {
		for _, org := range []uuid.UUID{o.DerivedOrg, o.DestinationOrg} {
			shut, err := a.ssoShuts(r, c, org)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar la política de la organización.")
				return
			}
			if shut {
				continue next
			}
		}
		out.Sources = append(out.Sources, propSourceJSON{Source: o.Derived, Destination: o.Destination, JigProject: o.JigProject, Trunk: o.Trunk,
			From: o.From, To: o.Tip, ConfirmPrivate: o.Confirm})
	}
	ok(w, out)
}
