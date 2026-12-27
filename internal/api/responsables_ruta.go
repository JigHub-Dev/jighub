package api

// GET …/path-owners: quién revisa una ruta. Junta la regla de CODEOWNERS que la alcanza y las zonas protegidas de principal
// que la cubren (docs/diseno/QUIEN-REVISA-UNA-RUTA.md).

import (
	"context"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// maxOwnersFile es lo que se lee de CODEOWNERS; lo que pese más no decide nada.
const maxOwnersFile = 256 << 10

type pathOwnerJSON struct {
	User string `json:"user"` // persona u «org/equipo», con su nombre de hoy
	Team bool   `json:"team"`
}

type pathOwnersJSON struct {
	Path         string          `json:"path"`
	Tx           uint64          `json:"tx"`
	Codeowners   bool            `json:"has_codeowners"`
	Unread       string          `json:"unread_reason,omitempty"`
	Owners       []pathOwnerJSON `json:"owners"`
	Pattern      string          `json:"pattern,omitempty"` // la regla que decidió
	Line         int             `json:"line,omitempty"`
	Zones        []string        `json:"zones"` // zonas protegidas de principal que la cubren
	ZonesUnknown bool            `json:"zones_unknown,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/path-owners"] = opDoc{Tag: tCodigo, Summary: "Quién revisa una ruta (CODEOWNERS y zonas protegidas)", Public: true, Perm: authz.ProjectRead, Resp: pathOwnersJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "Ruta de un archivo."}, pRef},
		Desc:  "La regla de `CODEOWNERS` (la de la raíz en `ref`) que alcanza la ruta y las zonas protegidas de hoy que la cubren. La ruta no tiene que existir: sirve antes de crear el archivo."}
}

func (a *API) pathOwners(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid || rel == "" || len(rel) > 4096 {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path: la ruta de un archivo.")
		return
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	ctx := r.Context()
	if !fixed {
		tree, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
		if err != nil {
			a.failJD(w, err)
			return
		}
		tx = tree.Tx
	}
	out := pathOwnersJSON{Path: rel, Tx: tx, Owners: []pathOwnerJSON{}, Zones: []string{}}
	b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, tx, "CODEOWNERS", maxOwnersFile)
	switch {
	case jigd.IsNotFound(err):
	case err != nil:
		a.failJD(w, err)
		return
	case int64(len(b)) < info.Size:
		out.Codeowners, out.Unread = true, "pesa demasiado o llegó incompleto"
	default:
		out.Codeowners = true
		file := codeowners.Parse(string(b))
		if file.Cut {
			out.Unread = file.CutWhy
			break
		}
		rule, found := file.Match(rel)
		if !found {
			break
		}
		out.Pattern, out.Line = rule.Pattern, rule.Line
		owners, err := a.ownersToday(ctx, org, rule.Owners)
		if err != nil {
			a.failProp(w, err)
			return
		}
		out.Owners = owners[0]
	}
	if jigd.TrunkOf(ctx) == "" {
		out.Zones, out.ZonesUnknown = a.zonesOf(ctx, p, rel)
	}
	ok(w, out)
}

// ownersToday pone a cada responsable su nombre de hoy, sin repetir; una lista de salida por cada lista de nombres. Las
// cuentas y los nombres de la organización se leen una vez para todas.
func (a *API) ownersToday(ctx context.Context, org store.Organization, lists ...[]string) ([][]pathOwnerJSON, error) {
	oldSlugs, err := antes.OrgSlugs(ctx, a.d.Q, org.ID, org.Slug)
	if err != nil {
		return nil, err
	}
	var handles []string
	for _, names := range lists {
		for _, name := range names {
			if h := strings.ToLower(name); !strings.Contains(h, "/") && !slices.Contains(handles, h) {
				handles = append(handles, h)
			}
		}
	}
	users, err := antes.Users(ctx, a.d.Q, handles)
	if err != nil {
		return nil, err
	}
	all := make([][]pathOwnerJSON, len(lists))
	for i, names := range lists {
		out := []pathOwnerJSON{}
		for _, name := range names {
			o := pathOwnerJSON{User: name}
			if slug, team, cut := strings.Cut(name, "/"); cut {
				o.Team = true
				if slices.Contains(oldSlugs, strings.ToLower(slug)) {
					o.User = org.Slug + "/" + team
				}
			} else if u, found := users[strings.ToLower(name)]; found {
				o.User = u.Handle
			}
			if !slices.ContainsFunc(out, func(x pathOwnerJSON) bool { return strings.EqualFold(x.User, o.User) }) {
				out = append(out, o)
			}
		}
		all[i] = out
	}
	return all, nil
}

// zonesOf son las zonas protegidas de principal que cubren la ruta; unknown si no se pudo saber.
func (a *API) zonesOf(ctx context.Context, p store.Project, rel string) (zones []string, unknown bool) {
	zones = []string{}
	pol, err := a.t.JD.ApprovalPolicy(ctx, p.JigdProject)
	if err != nil {
		return zones, true
	}
	if !pol.Enabled || len(pol.Zones) == 0 {
		return zones, false
	}
	zf, err := a.t.JD.ZoneFor(ctx, p.JigdProject, rel)
	if err != nil {
		return zones, true
	}
	if zf.Held {
		for _, z := range zf.Zones {
			zones = append(zones, z.Zone)
		}
	}
	return zones, false
}
