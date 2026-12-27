package api

// Copiar los ajustes de un proyecto a otros de la organización por la API (docs/diseno/copiar-ajustes.md). Las reglas y los
// permisos de cada proyecto están en internal/copiarajustes; con un token, cada comprobación respeta su alcance.

import (
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/copiarajustes"
	"jighub/internal/labels"
	"jighub/internal/secciones"
)

type settingsCopyIn struct {
	// Source es el proyecto de origen y Projects los de destino, por su nombre corto.
	Source   string   `json:"source"`
	Projects []string `json:"projects"`
	// Settings es qué copiar: labels, sections, autolinks, properties, participation, categories, milestones, reviews,
	// automations. Los del enjambre se copian solo en la web.
	Settings []string `json:"settings"`
	// DryRun dice qué cambiaría sin cambiar nada.
	DryRun bool `json:"dry_run,omitempty"`
	// SectionsToTurnOn son, por proyecto, las secciones apagadas que se pueden encender: lo que dio `sections_turned_on` con
	// dry_run. Al aplicar no se enciende ninguna otra.
	SectionsToTurnOn map[string][]string `json:"sections_to_turn_on,omitempty"`
}

type settingsCopyResultJSON struct {
	Project string   `json:"project"`
	Changes []string `json:"changes"`
	Skipped []string `json:"skipped"`
	Failed  []string `json:"failed"`
	Warning string   `json:"warning,omitempty"`
	// SectionsTurnedOn son las secciones (issues, wiki, discussions) que aquí están apagadas y se encienden; con dry_run, las
	// que se encenderían.
	SectionsTurnedOn []string `json:"sections_turned_on"`
	// Parts cuenta por ajuste lo copiado, lo que se deja y lo que falló.
	Parts []settingsCopyPartJSON `json:"parts"`
	// Error es por qué no se tocó el proyecto.
	Error string `json:"error,omitempty"`
}

type settingsCopyPartJSON struct {
	Setting string `json:"setting"`
	Copied  int    `json:"copied"` // con dry_run, lo que se copiaría
	Skipped int    `json:"skipped"`
	Failed  int    `json:"failed"`
}

type settingsCopyJSON struct {
	Source  string                   `json:"source"`
	Applied bool                     `json:"applied"`
	Notes   []string                 `json:"notes"`
	Results []settingsCopyResultJSON `json:"results"`
}

func (a *API) registerSettingsCopy() {
	a.handle("POST /api/v1/orgs/{org}/settings-copy", a.need(a.settingsCopy))
}

func (a *API) settingsCopy(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.accountsReady(w) {
		return
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	var in settingsCopyIn
	if !readStrict(w, r, &in) {
		return
	}
	req := copiarajustes.Request{Source: in.Source, Targets: in.Projects}
	for _, k := range in.Settings {
		if copiarajustes.Kind(k).Swarm() {
			fail(w, http.StatusBadRequest, "invalid_request", "Los ajustes del enjambre los copia una persona en la web; por la API solo se leen (GET …/swarm/settings).")
			return
		}
		req.Kinds = append(req.Kinds, copiarajustes.Kind(k))
	}
	req.TurnOn = map[string][]secciones.Section{}
	for slug, names := range in.SectionsToTurnOn {
		key := strings.ToLower(strings.TrimSpace(slug))
		for _, n := range names {
			sec, known := sectionNamed(n)
			if !known {
				failDetails(w, http.StatusBadRequest, "invalid_request", "«"+n+"» no es una sección: issues, wiki o discussions.",
					campoerr.Dato{Field: "sections", Allowed: []string{"issues", "wiki", "discussions"}})
				return
			}
			req.TurnOn[key] = append(req.TurnOn[key], sec)
		}
	}
	// Las etiquetas se crean y cambian sin conversación: no hace falta el servicio de la web.
	svc := &copiarajustes.Service{Q: a.d.Q, Authz: a.d.Authz, Accounts: a.d.Accounts, Labels: labels.New(a.d.Q, nil)}
	if a.com.Com != nil {
		svc.Community = a.com.Com
	}
	svc.Issues, svc.Proposals, svc.Automation = a.iss.Issues, a.prop.Props, a.auto.Automations
	rep, err := svc.Run(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, org, req, !in.DryRun)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := settingsCopyJSON{Source: rep.Source, Applied: rep.Applied, Notes: listed(rep.Notes), Results: []settingsCopyResultJSON{}}
	for _, x := range rep.Results {
		parts := []settingsCopyPartJSON{}
		for _, p := range x.Parts {
			parts = append(parts, settingsCopyPartJSON{Setting: string(p.Kind), Copied: p.Changed, Skipped: p.Skipped, Failed: p.Failed})
		}
		out.Results = append(out.Results, settingsCopyResultJSON{Project: x.Slug, Changes: listed(x.Changes), Skipped: listed(x.Skipped),
			Failed: listed(x.Failed), Warning: x.Warning, SectionsTurnedOn: sectionKeys(x.TurnsOn), Parts: parts, Error: x.Error})
	}
	ok(w, out)
}

// sectionKeys nombra las secciones como `sections` en el proyecto.
func sectionKeys(list []secciones.Section) []string {
	out := []string{}
	for _, s := range list {
		if s == secciones.Discussions {
			out = append(out, "discussions")
		} else {
			out = append(out, string(s))
		}
	}
	return out
}

// sectionNamed es la inversa de sectionKeys.
func sectionNamed(name string) (secciones.Section, bool) {
	for _, s := range []secciones.Section{secciones.Issues, secciones.Wiki, secciones.Discussions} {
		if sectionKeys([]secciones.Section{s})[0] == name {
			return s, true
		}
	}
	return "", false
}

// listed deja una lista vacía como [] y no como null.
func listed(l []string) []string {
	if l == nil {
		return []string{}
	}
	return l
}

func init() {
	docs["POST /api/v1/orgs/{org}/settings-copy"] = opDoc{Tag: tOrgs, Summary: "Copiar ajustes de un proyecto a otros", Perm: authz.ProjectSettings,
		Body: settingsCopyIn{}, Resp: settingsCopyJSON{},
		Desc: "Personas y agentes de la organización. A una persona le pide `project.read` en el origen (`project.settings` para sus referencias) y `project.settings` en cada destino, hasta 30. A un agente le pide `project.settings` en el token, en el origen y en todos los destinos, y que quien responde por él también pueda hoy; si falta en uno no se copia nada. Las secciones, a un agente, solo con `project.sections` marcado (si no, lo dice `notes`), y encender una que guarda contenido la pide una persona (sale en `skipped`). Con `categories` (categorías de discusión) y `milestones` (hitos abiertos, sin sus issues ni las fechas pasadas) se añade lo que falta por nombre; `milestones` pide además `project.land` en cada destino. `reviews` (reglas de revisión; `project.settings` en el origen) solo endurece y pone lo que el destino no tenga configurado, y a un agente solo lo que puede encender a mano. `automations` (`project.settings` en el origen) crea a nombre de quien copia las encendidas que no asignan personas, con los permisos de crearlas. Los tipos de issue son de la organización: ya valen en todos los proyectos. `parts` cuenta por ajuste. No quita nada del destino; un proyecto que no se puede cambiar o que falla lo dice en su resultado y no para a los demás. Con `dry_run` no cambia nada. `sections_turned_on` dice, por proyecto, qué secciones apagadas se encienden. Al aplicar solo se encienden las que vengan en `sections_to_turn_on` (lo que dio `dry_run`); las demás siguen apagadas y salen en `skipped`."}
}
