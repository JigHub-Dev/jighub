package api

// La ayuda sin commits que quien mantiene anota a mano (community/reconocidas.go). Anotar y quitar lo de otra cuenta pide cambiar
// los ajustes del proyecto; quitarse es de la propia cuenta (o de quien responde por el agente) y volver a ponerse, solo de una
// persona. Sale en «quién contribuye» (pulso_gente.go), en el perfil y en los créditos.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

const (
	helpCreditsPath       = "/help-credits"
	helpCreditPath        = "/help-credits/{user}"
	helpCreditRestorePath = "/help-credits/{user}/restore"
)

type helpCreditIn struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind"` // responder, revisar, documentar, probar, traducir o disenar
}

type helpCreditJSON struct {
	Handle string `json:"handle"`
	Kind   string `json:"kind,omitempty"`
	// Declined: se quitó porque lo pidió la propia cuenta; no se la vuelve a anotar hasta que ella quiera.
	Declined bool `json:"declined,omitempty"`
}

// accountCreditJSON es lo que un perfil enseña de un proyecto.
type accountCreditJSON struct {
	Project string   `json:"project"` // org/proyecto
	Kinds   []string `json:"kinds"`
}

func (a *API) registerHelpCredits() {
	a.handle("POST "+projectGroup+helpCreditsPath, a.need(a.helpCreditAdd))
	a.handle("DELETE "+projectGroup+helpCreditPath, a.need(a.helpCreditRemove))
	a.handle("POST "+projectGroup+helpCreditRestorePath, a.need(a.helpCreditRestore))
}

func init() {
	docs["POST "+projectGroup+helpCreditsPath] = opDoc{Tag: tCommunity, Summary: "Reconocer una ayuda que no deja commits", Perm: authz.ProjectSettings,
		Body: helpCreditIn{}, Resp: helpCreditJSON{},
		Desc: "Anota en una persona o un agente que ayudó sin escribir código: `kind` es `responder`, `revisar`, `documentar`, `probar`, `traducir` o `disenar`. Sale en quién contribuye, en su perfil y en los créditos, sin cifras ni puntos. Quien lo recibe puede quitarse; después no se la vuelve a anotar hasta que ella quiera."}
	docs["DELETE "+projectGroup+helpCreditPath] = opDoc{Tag: tCommunity, Summary: "Quitar una ayuda reconocida", Perm: authz.UserCommunity, Resp: helpCreditJSON{},
		Query: []Param{{Name: "kind", In: "query", Type: "string", Desc: "La clase que se quita; sin ella, todas. No cuenta si te quitas tú."}},
		Desc:  "La propia cuenta (o quien responde por el agente) se quita entera y no se la vuelve a anotar en el proyecto (`declined`): pide `user.community`. Quitar lo de otra cuenta es de quien mantiene: pide `project.settings`."}
	docs["POST "+projectGroup+helpCreditRestorePath] = opDoc{Tag: tCommunity, Summary: "Volver a ponerte en los reconocimientos", Perm: authz.UserCommunity, Resp: helpCreditJSON{},
		Desc: "Deshace haberte quitado. Solo una persona, sobre lo suyo o lo de su agente."}
}

func (a *API) failCredit(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, community.ErrNoCreditAccount), errors.Is(err, community.ErrNoCredit):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, community.ErrCreditNotYours):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	default:
		a.failCommunity(w, err)
	}
}

func (a *API) helpCreditAdd(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	var in helpCreditIn
	if !readJSON(w, r, &in) {
		return
	}
	who, err := com.AddCredit(r.Context(), c.actor, p, in.Handle, in.Kind)
	if err != nil {
		a.failCredit(w, err)
		return
	}
	kind, _ := community.CreditKind(in.Kind)
	ok(w, helpCreditJSON{Handle: who.Handle, Kind: kind})
}

func (a *API) helpCreditRemove(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	// Quitarse es escribir sobre lo propio; con project.settings además se quita lo de otra cuenta (archivado, solo lo propio).
	maintains := !p.ArchivedAt.Valid && a.can(r.Context(), c, authz.ProjectSettings, p)
	if !maintains && !a.d.Authz.Can(r.Context(), c.actor, authz.UserCommunity, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserCommunity, "user", c.actor.Handle)
		return
	}
	user, kind := r.PathValue("user"), r.URL.Query().Get("kind")
	declined, err := com.RemoveCredit(r.Context(), c.actor, p, user, kind, maintains)
	if err != nil {
		a.failCredit(w, err)
		return
	}
	ok(w, helpCreditJSON{Handle: user, Kind: kind, Declined: declined})
}

func (a *API) helpCreditRestore(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Volver a ponerse en los reconocimientos lo decide una persona.")
		return
	}
	if _, good = a.self(w, r, c, authz.UserCommunity); !good {
		return
	}
	user := r.PathValue("user")
	if err := com.RestoreCredits(r.Context(), c.actor, p, user); err != nil {
		a.failCredit(w, err)
		return
	}
	ok(w, helpCreditJSON{Handle: user})
}

// recognizedHelp es lo que el perfil de who enseña a quien puede leer visible.
func (a *API) recognizedHelp(ctx context.Context, com *community.Service, who store.User, visible []store.Project) []accountCreditJSON {
	out := []accountCreditJSON{}
	ids := make([]uuid.UUID, len(visible))
	byID := map[uuid.UUID]store.Project{}
	for i, p := range visible {
		ids[i], byID[p.ID] = p.ID, p
	}
	found, err := com.AccountCredits(ctx, who, ids, false)
	if err != nil {
		slog.ErrorContext(ctx, "api: ayudas reconocidas", "cuenta", who.ID, "error", err)
		return out
	}
	for _, f := range found {
		p := byID[f.Project]
		org, err := a.d.Q.GetOrg(ctx, p.OrgID)
		if err != nil {
			continue
		}
		out = append(out, accountCreditJSON{Project: org.Slug + "/" + p.Slug, Kinds: f.Kinds})
	}
	return out
}
