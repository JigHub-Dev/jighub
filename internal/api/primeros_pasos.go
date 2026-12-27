package api

// Cómo trabajar en un proyecto con jig: las mismas órdenes que la web enseña en «Primeros pasos», para quien llega por la API, MCP o
// `jh`. Las arma internal/onboarding.

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
)

// JigAccess es desde dónde se trabaja con jig en esta instalación: Folders, en la máquina donde corre jigd; Remote, la dirección de
// jigd para entrar desde otra. Sin ninguna de las dos solo quedan la web y la API.
type JigAccess struct {
	Folders bool
	Remote  string
}

// SetJigAccess lo conecta la web, que lee la configuración.
func (a *API) SetJigAccess(j JigAccess) { a.jigAccess = j }

type stepJSON struct {
	Title   string `json:"title"`
	Command string `json:"command,omitempty"`
	Note    string `json:"note,omitempty"`
}

type firstStepsJSON struct {
	JigProject string `json:"jig_project"`
	// Where: `server` (carpetas de jig en la máquina de jigd), `remote` (instalar jig y entrar por red) o `none` (solo web y API).
	Where string     `json:"where"`
	Steps []stepJSON `json:"steps"`
}

var firstStepsRoute = "GET " + projectGroup + "/first-steps"

func init() {
	docs[firstStepsRoute] = opDoc{Tag: tProys, Summary: "Cómo trabajar en el proyecto con jig", Perm: authz.ProjectRead, Resp: firstStepsJSON{},
		Desc: "Las órdenes de jig para este proyecto, en orden. `where` es `server` si se trabaja en la máquina donde corre jigd, `remote` si se instala jig y se entra por red, y `none` si esta instalación no ofrece jig desde fuera (entonces `steps` va vacío y se cambia por la web o con `POST …/commits`)."}
}

func (a *API) registerFirstSteps() { a.handle(firstStepsRoute, a.need(a.firstSteps)) }

func (a *API) firstSteps(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	out := firstStepsJSON{JigProject: p.JigdProject, Where: "none", Steps: []stepJSON{}}
	var steps []onboarding.Step
	switch {
	case a.jigAccess.Remote != "": // primero: las órdenes por red valen desde cualquier máquina, también la de jigd
		out.Where = "remote"
		lang := a.LanguageOf(r.Context(), c.actor.ID, r.Header.Get("Accept-Language"))
		steps = onboarding.RemoteStepsIn(idioma.Con(r.Context(), string(lang)), strings.TrimRight(a.d.BaseURL, "/"), a.jigAccess.Remote, "/"+org.Slug+"/"+p.Slug, p.JigdProject)
	case a.jigAccess.Folders:
		out.Where, steps = "server", onboarding.FirstSteps(p.JigdProject, onboarding.LangOther, true).Work
	}
	if a.forks.Props != nil { // en un derivado, lo que entra no llega al original hasta que se propone
		if o, from := a.forks.Props.PullOrigin(r.Context(), p, a.pullMay(c)); o != nil {
			g := onboarding.Guide{Work: steps}
			g.ForkIn(r.Context(), from.Slug+"/"+o.Slug)
		}
	}
	for _, s := range steps {
		out.Steps = append(out.Steps, stepJSON{Title: s.Title, Command: s.Command, Note: s.Note})
	}
	ok(w, out)
}
