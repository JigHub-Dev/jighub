package api

// Quién edita la wiki y si admite sugerencias (internal/wiki), las casillas de la portada de la wiki. Lo decide el servicio, lo
// mismo que en la web.

import (
	"net/http"

	"jighub/internal/authz"
)

const wikiSettingsPath = wikiPath + "/settings"

type wikiSettingsBody struct {
	MaintainersOnly *bool `json:"maintainers_only,omitempty"`
	Suggestions     *bool `json:"suggestions,omitempty"` // quien no la edita puede sugerir
}

func init() {
	docs["GET "+wikiSettingsPath] = opDoc{Tag: tProys, Summary: "Quién edita la wiki", Perm: authz.ProjectSettings, Resp: wikiSettingsBody{},
		Desc: "Para quien mantiene el proyecto."}
	docs["PUT "+wikiSettingsPath] = opDoc{Tag: tProys, Summary: "Cambiar quién edita la wiki", Perm: authz.ProjectSettings, Body: wikiSettingsBody{}, Resp: wikiSettingsBody{},
		Desc: "Con `maintainers_only` solo la edita quien mantiene: un agente puede encenderlo, no apagarlo. Con `suggestions`, quien lee la wiki y no la edita puede sugerir cambios: un agente puede apagarlo, no encenderlo. Manda uno de los dos."}
}

func (a *API) registerWikiSettings() {
	a.handle("GET "+wikiSettingsPath, a.need(a.wikiSettingsGet))
	a.handle("PUT "+wikiSettingsPath, a.need(a.wikiSettingsPut))
}

func (a *API) wikiSettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return
	}
	if !a.d.Authz.Can(r.Context(), c.actor, authz.ProjectSettings, authz.ProjectRes(wc.p)) {
		a.deny(w, r, c, authz.ProjectSettings, "project", wc.p.Slug)
		return
	}
	a.wikiSettingsNow(w, r, wc)
}

// wikiSettingsNow contesta con los dos ajustes como están.
func (a *API) wikiSettingsNow(w http.ResponseWriter, r *http.Request, wc wikiCtx) {
	only, err := a.wiki.MaintainersOnly(r.Context(), wc.p.ID)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	suggestions, err := a.wiki.SuggestionsOn(r.Context(), wc.p.ID)
	if err != nil {
		a.failWiki(w, err)
		return
	}
	ok(w, wikiSettingsBody{MaintainersOnly: &only, Suggestions: &suggestions})
}

func (a *API) wikiSettingsPut(w http.ResponseWriter, r *http.Request, c caller) {
	wc, good := a.wikiFor(w, r, c)
	if !good {
		return
	}
	who, good := a.wikiWho(w, r, c)
	var in wikiSettingsBody
	if !good || !readStrict(w, r, &in) {
		return
	}
	var err error
	switch {
	case (in.MaintainersOnly == nil) == (in.Suggestions == nil):
		fail(w, http.StatusBadRequest, "invalid_request", "Manda `maintainers_only` o `suggestions`, de uno en uno.")
		return
	case in.MaintainersOnly != nil:
		err = a.wiki.SetMaintainersOnly(r.Context(), wc.p, who, *in.MaintainersOnly, c.ip)
	default:
		err = a.wiki.SetSuggestions(r.Context(), wc.p, who, *in.Suggestions, c.ip)
	}
	if err != nil {
		a.failWiki(w, err)
		return
	}
	a.wikiSettingsNow(w, r, wc)
}
