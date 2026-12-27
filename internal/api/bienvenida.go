package api

// Primeros pasos de la cuenta: la lista de `/bienvenida`, cada paso marcado con un dato real, para quien la mira desde la API, MCP o
// `jh`. La arma la web, que es quien sabe qué se ofrece en esta instalación.

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
)

// AccountStep es un primer paso de una cuenta. Href es la página de la web donde se hace.
type AccountStep struct {
	Group, Title, Detail, Href string
	Done                       bool
}

// AccountSteps da los pasos de la persona u; lo conecta la web.
type AccountSteps func(ctx context.Context, u store.User) ([]AccountStep, error)

// SetAccountSteps conecta la lista de la web; sin ella la ruta contesta 503.
func (a *API) SetAccountSteps(f AccountSteps) { a.accountSteps = f }

type accountStepJSON struct {
	Group  string `json:"group"`
	Title  string `json:"title"`
	Detail string `json:"detail"`
	Done   bool   `json:"done"`
	URL    string `json:"url"`
}

type accountStepsJSON struct {
	Done  int               `json:"done"`
	Total int               `json:"total"`
	Steps []accountStepJSON `json:"steps"`
}

const accountStepsRoute = "GET /api/v1/user/first-steps"

func init() {
	docs[accountStepsRoute] = opDoc{Tag: tCuenta, Summary: "Tus primeros pasos", Perm: authz.UserRead, Resp: accountStepsJSON{},
		Desc: "Los pasos de «Primeros pasos» de tu cuenta, cada uno marcado según lo que ya hiciste, con la página donde se hace. Son de la cuenta de una persona: a un agente se le responde 403."}
}

func (a *API) registerAccountSteps() { a.handle(accountStepsRoute, a.need(a.accountFirstSteps)) }

func (a *API) accountFirstSteps(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "needs_person", "Los primeros pasos son de la cuenta de una persona. Un agente empieza por sus issues y sus proyectos.")
		return
	}
	if a.accountSteps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece los primeros pasos por la API.")
		return
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer tu cuenta.")
		return
	}
	// Los títulos salen en el idioma que se pide, como los errores (idioma_errores.go).
	lang := a.LanguageOf(r.Context(), c.actor.ID, r.Header.Get("Accept-Language"))
	steps, err := a.accountSteps(idioma.Con(r.Context(), string(lang)), u)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los datos de tu cuenta.")
		return
	}
	out := accountStepsJSON{Total: len(steps), Steps: []accountStepJSON{}}
	base := strings.TrimRight(a.d.BaseURL, "/")
	for _, s := range steps {
		if s.Done {
			out.Done++
		}
		out.Steps = append(out.Steps, accountStepJSON{Group: s.Group, Title: s.Title, Detail: s.Detail, Done: s.Done, URL: base + s.Href})
	}
	ok(w, out)
}
