package api

// Las insignias que una persona publica a mano (internal/analysis/insignias.go): cobertura, propuestas abiertas y, en un
// proyecto que no es público, el verde del tronco.
//
//	GET    …/badges/publication   qué está publicado, con el texto para pegar (project.land)
//	PUT    …/badges/publication   {badge, published}: publicar es de una persona; retirar, de quien mantiene
//	POST   …/badges/key           clave nueva para verlas en un proyecto que no es público (solo una persona)
//	DELETE …/badges/key           anular la clave

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"jighub/internal/analysis"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

type publishedBadgeJSON struct {
	Badge     string `json:"badge"` // cobertura | propuestas | verde
	Published bool   `json:"published"`
	Title     string `json:"title"`
	Image     string `json:"image"`
	Markdown  string `json:"markdown"`
}

type badgePublicationJSON struct {
	Public       bool                 `json:"public"` // el proyecto se ve sin cuenta: las publicadas no piden clave
	Badges       []publishedBadgeJSON `json:"badges"`
	KeyCreatedAt *time.Time           `json:"key_created_at,omitempty"`
}

type badgePublicationIn struct {
	Badge     string `json:"badge"`
	Published bool   `json:"published"`
}

type badgeKeyJSON struct {
	Key    string               `json:"key"` // solo sale aquí
	Badges []publishedBadgeJSON `json:"badges"`
}

func (a *API) registerPublishedBadges() {
	b := projectGroup + "/badges"
	a.handle("GET "+b+"/publication", a.need(a.badgePublication))
	a.handle("PUT "+b+"/publication", a.need(a.badgePublicationPut))
	a.handle("POST "+b+"/key", a.need(a.badgeKeyNew))
	a.handle("DELETE "+b+"/key", a.need(a.badgeKeyDelete))
}

func (a *API) shields(org store.Organization, p store.Project, got analysis.Publication, key string) []publishedBadgeJSON {
	base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
	out := []publishedBadgeJSON{}
	for _, name := range []string{analysis.BadgeCoverage, analysis.BadgeProposals, analysis.BadgeGreen} {
		sh, _ := community.PublishedShield(base, p.Name, name, key)
		out = append(out, publishedBadgeJSON{Badge: name, Published: got.Has(name), Title: sh.Title, Image: sh.Image, Markdown: sh.Markdown})
	}
	return out
}

func (a *API) badgePublication(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.analysisProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	a.answerPublication(w, r, org, p)
}

func (a *API) answerPublication(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project) {
	got, err := a.t.Analysis.Publication(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	out := badgePublicationJSON{Public: a.d.Authz.Can(r.Context(), authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(p)),
		Badges: a.shields(org, p, got, "")}
	if !got.KeyAt.IsZero() {
		out.KeyCreatedAt = &got.KeyAt
	}
	ok(w, out)
}

func (a *API) badgePublicationPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in badgePublicationIn
	if !readStrict(w, r, &in) {
		return
	}
	if err := a.t.Analysis.SetBadge(r.Context(), p, in.Badge, in.Published, c.actor, c.ip); err != nil {
		failBadge(w, err)
		return
	}
	a.answerPublication(w, r, org, p)
}

func (a *API) badgeKeyNew(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	key, err := a.t.Analysis.NewBadgeKey(r.Context(), p, c.actor, c.ip)
	if err != nil {
		failBadge(w, err)
		return
	}
	got, err := a.t.Analysis.Publication(r.Context(), p.ID)
	if err != nil {
		failAnalysis(w, err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	created(w, badgeKeyJSON{Key: key, Badges: a.shields(org, p, got, key)})
}

func (a *API) badgeKeyDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.analysisProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	if err := a.t.Analysis.RemoveBadgeKey(r.Context(), p, c.actor, c.ip); err != nil {
		failBadge(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func failBadge(w http.ResponseWriter, err error) {
	if errors.Is(err, analysis.ErrBadge) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "badge", analysis.KnownBadges)
		return
	}
	failAnalysis(w, err)
}

func init() {
	b := projectGroup + "/badges"
	for k, v := range map[string]opDoc{
		"GET " + b + "/publication": {Tag: tAnalysis, Summary: "Insignias publicadas", Perm: authz.ProjectLand, Resp: badgePublicationJSON{},
			Desc: "Las de cobertura, propuestas abiertas y verde que una persona publica a mano. Apagadas de fábrica."},
		"PUT " + b + "/publication": {Tag: tAnalysis, Summary: "Publicar o retirar una insignia", Perm: authz.ProjectSettings, Body: badgePublicationIn{}, Resp: badgePublicationJSON{},
			Desc: "`badge` es `cobertura`, `propuestas` o `verde`. Publicar lo hace solo una persona (403 a un agente); retirar, quien mantiene. Queda en la auditoría."},
		"POST " + b + "/key": {Tag: tAnalysis, Summary: "Crear la clave de insignias", Perm: authz.ProjectSettings, Resp: badgeKeyJSON{}, Status: 201,
			Desc: "Solo una persona. La clave sale una vez, la anterior deja de valer y solo sirve para ver las insignias publicadas (`?clave=`) de un proyecto que no es público. Queda en la auditoría."},
		"DELETE " + b + "/key": {Tag: tAnalysis, Summary: "Anular la clave de insignias", Perm: authz.ProjectSettings, NoContent: true},
	} {
		docs[k] = v
	}
}
