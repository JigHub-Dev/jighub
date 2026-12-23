package api

// Las organizaciones de la instalación: GET /api/v1/instance/organizations, lo mismo que /admin/organizaciones. Solo lectura
// y solo para la persona que administra la instalación.

import (
	"net/http"
	"strings"
	"time"

	"jighub/internal/authz"
)

type instanceOrgJSON struct {
	Slug      string    `json:"slug"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"created_at"`
	Members   int       `json:"members"`
	Projects  int       `json:"projects"`
	Owners    []string  `json:"owners"` // los activos; vacío: nadie la dirige
}

type instanceOrgsJSON struct {
	Organizations []instanceOrgJSON `json:"organizations"`
	Total         int               `json:"total"`
	Truncated     bool              `json:"truncated"`
}

func (a *API) registerInstanceOrgs() {
	a.handle("GET /api/v1/instance/organizations", a.need(a.instanceOrgs))
}

func (a *API) instanceOrgs(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "organizations")
		return
	}
	var text *string
	if v := strings.TrimSpace(r.URL.Query().Get("q")); v != "" {
		text = &v
	}
	rows, err := a.d.Q.AdminListOrgs(r.Context(), text)
	if err != nil {
		fail(w, http.StatusInternalServerError, "internal", "No se pudo leer la lista de organizaciones.")
		return
	}
	ownerless := r.URL.Query().Get("ownerless") == "true"
	out := instanceOrgsJSON{Organizations: []instanceOrgJSON{}}
	for _, o := range rows {
		if ownerless && o.Owners != "" {
			continue
		}
		out.Total++
		if len(out.Organizations) == instanceAccountRows {
			out.Truncated = true
			continue
		}
		owners := []string{}
		if o.Owners != "" {
			owners = strings.Split(o.Owners, ", ")
		}
		out.Organizations = append(out.Organizations, instanceOrgJSON{Slug: o.Slug, Name: o.Name, CreatedAt: o.CreatedAt.Time,
			Members: int(o.Members), Projects: int(o.Projects), Owners: owners})
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
