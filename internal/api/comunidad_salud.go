package api

// La salud de comunidad de un proyecto: la misma lista de estándares de la pestaña Comunidad (descripción, licencia, guía,
// conducta, seguridad…), con dónde poner lo que falta. Sirve a un agente para saber qué añadir.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/onboarding"
	"jighub/internal/store"
)

type healthItemJSON struct {
	Key       string `json:"key"`
	Label     string `json:"label"`
	Help      string `json:"help"`
	Done      bool   `json:"done"`
	Inherited bool   `json:"inherited,omitempty"` // lo da el proyecto `perfil` de la organización
	Detail    string `json:"detail,omitempty"`    // lo encontrado: una ruta, la licencia…
	AddAt     string `json:"add_at,omitempty"`    // si falta y es un archivo: la ruta con la que se añade
	Setting   bool   `json:"setting,omitempty"`   // si falta, se cambia en los ajustes del proyecto, no con un archivo
	Template  string `json:"template,omitempty"`  // si falta: un texto de partida para ese archivo, con huecos que rellenar
}

type communityHealthJSON struct {
	Standards []healthItemJSON `json:"standards"`
	// Pending: el índice de rutas no llega a la punta; lo que sale como que falta puede estar.
	Pending bool `json:"pending,omitempty"`
	// Met y Total son el resumen: solo para quien mantiene, como en la web.
	Met   *int `json:"met,omitempty"`
	Total *int `json:"total,omitempty"`
}

func (a *API) registerCommunityHealth() {
	a.handle("GET /api/v1/projects/{org}/{project}/community-health", a.any(a.communityHealth))
}

func init() {
	docs["GET "+projectGroup+"/community-health"] = opDoc{Tag: tCommunity, Summary: "Salud de comunidad de un proyecto", Public: true, Perm: authz.ProjectRead, Resp: communityHealthJSON{},
		Query: []Param{{Name: "license", In: "query", Type: "string", Desc: "`mit`, `apache-2.0`, `bsd-3-clause` o `isc`: si falta la licencia, `template` trae su texto."}},
		Desc:  "Qué tiene y qué le falta a un proyecto para quien llega: descripción, Léame, licencia, código de conducta, guía para contribuir, política de seguridad, soporte, plantillas, temas y discusiones. Lo heredado del proyecto `perfil` cuenta si quien llama puede leerlo. `add_at` es la ruta con la que se añade lo que falta y `template`, un texto de partida para ese archivo; el de la licencia solo sale si se elige una con `license`, con el nombre de la organización como titular. El resumen `met` de `total` solo lo recibe quien tiene `project.settings`."}
}

// standardsOf evalúa los estándares de comunidad de p para quien llama: lo que hereda de `perfil` cuenta si lo puede leer.
func (a *API) standardsOf(ctx context.Context, c caller, com *community.Service, org store.Organization, p store.Project) ([]community.Standard, error) {
	root, err := com.RootFiles(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	files, profile := a.communityFiles(ctx, c, org, p, root)
	in := community.StandardInput{Description: p.Description, Files: files, Root: root, Topics: p.Topics, DiscussionsOn: p.DiscussionsOn}
	if profile != nil {
		in.ProfileName = org.Slug + "/" + profile.Slug
		if in.ProfileRoot, err = com.RootFiles(ctx, profile.ID); err != nil {
			return nil, err
		}
	}
	f, err := a.d.Q.GetProjectFacets(ctx, p.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err // sin ella diría que falta la licencia
	}
	in.License = f.License
	return community.StandardsOf(in), nil
}

func (a *API) communityHealth(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	license := r.URL.Query().Get("license")
	if !onboarding.ValidLicense(license) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "license", onboarding.LicenseIDs())
		return
	}
	ctx := r.Context()
	list, err := a.standardsOf(ctx, c, com, org, p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos del proyecto.")
		return
	}
	out := communityHealthJSON{Standards: []healthItemJSON{}}
	for _, s := range list {
		item := healthItemJSON{Key: s.Key, Label: said(w, s.Label), Help: said(w, s.Help), Done: s.Done, Inherited: s.Inherited, Detail: said(w, s.Detail)}
		if !s.Done {
			item.AddAt, item.Setting = community.StandardPath(s.Key), s.Setting
			item.Template, _ = community.StarterText(s.Key, p.Name)
			if s.Key == "licencia" {
				item.Template = onboarding.LicenseText(license, org.Name, time.Now().UTC().Year())
			}
		}
		out.Standards = append(out.Standards, item)
	}
	if a.can(ctx, c, authz.ProjectSettings, p) {
		met, total := community.StandardsDone(list), len(list)
		out.Met, out.Total = &met, &total
	}
	if a.t.JD != nil {
		if folders, err := a.t.JD.Folders(ctx, p.JigdProject); err == nil && folders.Tip > 0 {
			st, err := a.d.Q.GetIndexState(ctx, p.ID)
			out.Pending = err != nil || uint64(st.TouchTip) < folders.Tip
		}
	}
	ok(w, out)
}
