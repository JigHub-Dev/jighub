package api

// Lo que en un proyecto espera respuesta de quien lo mantiene (community/esperan.go).

import (
	"net/http"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/wiki"
)

type awaitingItemJSON struct {
	Reason string    `json:"reason"` // unanswered, no_accepted_answer, first_contribution, help_offer, wiki_suggestion, report, appeal o held
	Kind   string    `json:"kind"`   // discussion, issue o proposal; en las colas, igual que reason
	Number int32     `json:"number,omitempty"`
	Title  string    `json:"title"`
	Author string    `json:"author,omitempty"`
	Since  time.Time `json:"since"`
	URL    string    `json:"url"`
	// Project (org/proyecto) solo va en la lista de una organización.
	Project string `json:"project,omitempty"`
}

type awaitingJSON struct {
	Days int                `json:"days"`
	Data []awaitingItemJSON `json:"data"`
	More bool               `json:"more,omitempty"`
}

func (a *API) registerAwaiting() {
	a.handle("GET /api/v1/projects/{org}/{project}/awaiting-reply", a.any(a.awaitingReply))
}

func init() {
	docs["GET "+projectGroup+"/awaiting-reply"] = opDoc{Tag: tCommunity, Summary: "Lo que espera respuesta de quien mantiene", Perm: authz.ProjectSettings, Resp: awaitingJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Desde hace más de cuántos días, de 1 a 365. Sin él, 7."}},
		Desc:  "Lo abierto que nadie de quienes mantienen el proyecto contestó: discusiones sin ninguna respuesta (`unanswered`), preguntas sin respuesta aceptada en las que no dijeron lo último (`no_accepted_answer`) y primeras contribuciones (`first_contribution`: discusión, issue o propuesta de una cuenta sin rol ni trabajo aceptado aquí). También las colas que puedes resolver: ofrecimientos de ayuda (`help_offer`), sugerencias a la wiki (`wiki_suggestion`, con `project.land`) y, solo para una persona, reportes (`report`), apelaciones (`appeal`) y textos retenidos (`held`). `since` es lo último que se dijo, o cuándo se abrió; lo que más lleva va primero. Hasta 100; `more` dice que hay más. No sale lo oculto, lo bloqueado, los borradores ni los anuncios."}
}

func (a *API) awaitingReply(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	days, good := intParam(w, r, "days", community.DefaultAwaitingDays, community.MaxAwaitingDays)
	if !good {
		return
	}
	may, good := a.awaitingMay(w, r, c, p)
	if !good {
		return
	}
	list, more, err := com.AwaitingReply(r.Context(), c.actor, p, days, may)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que espera respuesta.")
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
	out := awaitingJSON{Days: days, Data: []awaitingItemJSON{}, More: more}
	for _, x := range list {
		out.Data = append(out.Data, awaitingItemJSON{Reason: x.Reason, Kind: x.Kind, Number: x.Number, Title: x.Title, Author: x.Author,
			Since: x.Since, URL: base + x.Path})
	}
	ok(w, out)
}

// awaitingMay dice qué colas puede resolver quien llama, con su token: un agente nunca ve las que son de personas. Con falso ya
// contestó.
func (a *API) awaitingMay(w http.ResponseWriter, r *http.Request, c caller, p store.Project) (community.AwaitingMay, bool) {
	var may community.AwaitingMay
	ctx := r.Context()
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return may, good
	}
	may.Account, may.Person = u, c.actor.IsHuman()
	if a.wiki != nil && !secciones.Off(p, secciones.Wiki) && a.can(ctx, c, authz.ProjectLand, p) {
		maintains, err := a.wiki.Maintains(ctx, p, wiki.Who{User: *u, Actor: c.actor})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que espera respuesta.")
			return may, false
		}
		may.Wiki = maintains
	}
	return may, true
}
