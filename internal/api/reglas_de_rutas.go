package api

// Qué reglas afectan a lo que alguien va a entrar, antes de hacer land: GET …/land-status?path=…&trunk=… dice, además de si
// puede, las zonas protegidas y los responsables de cada ruta y las ventanas de congelación que rigen o vienen
// (docs/diseno/QUIEN-REVISA-UNA-RUTA.md). Solo lee: quien frena sigue siendo jig y la puerta de entrada.

import (
	"context"
	"net/http"
	"slices"
	"time"

	"jighub/internal/codeowners"
	"jighub/internal/congelacion"
	"jighub/internal/debajo"
	"jighub/internal/jigd"
	"jighub/internal/scope"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

// maxLandPaths es cuántas rutas se miran en una pregunta.
const maxLandPaths = 50

type landPathJSON struct {
	Path string `json:"path"`
	// Zones son las zonas protegidas que la cubren: lo que la toque espera a que lo apruebe una persona.
	Zones   []string        `json:"zones"`
	Owners  []pathOwnerJSON `json:"owners,omitempty"`  // según CODEOWNERS
	Pattern string          `json:"pattern,omitempty"` // la regla de CODEOWNERS que decidió
}

type landFreezeJSON struct {
	Trunk    string    `json:"trunk"` // vacío es todo el proyecto
	StartsAt time.Time `json:"starts_at"`
	EndsAt   time.Time `json:"ends_at"`
	Reason   string    `json:"reason"`
	Active   bool      `json:"active"`
}

// landQuery es lo que se pregunta además de «¿puedo?». Trunk vacío es no preguntar por ninguno en concreto.
type landQuery struct {
	Trunk string
	Paths []string
}

func (a *API) landQueryOf(w http.ResponseWriter, r *http.Request) (landQuery, bool) {
	var out landQuery
	q := r.URL.Query()
	out.Trunk = q.Get("trunk")
	if out.Trunk != "" && !scope.ValidTrunk(out.Trunk) {
		fail(w, http.StatusBadRequest, "invalid_request", "trunk no es un nombre de tronco.")
		return out, false
	}
	raw := q["path"]
	if len(raw) > maxLandPaths {
		fail(w, http.StatusBadRequest, "invalid_request", "Se miran como mucho 50 rutas en una pregunta.")
		return out, false
	}
	for _, x := range raw {
		if q.Get("since") != "" { // con since, una ruta puede llevar sus líneas (cambios_debajo.go)
			if file, _, err := debajo.SplitSpec(x); err == nil {
				x = file
			}
		}
		rel, valid := cleanPath(x)
		if !valid || rel == "" || len(rel) > 4096 {
			fail(w, http.StatusBadRequest, "invalid_request", "path tiene que ser la ruta de un archivo.")
			return out, false
		}
		if !slices.Contains(out.Paths, rel) {
			out.Paths = append(out.Paths, rel)
		}
	}
	if len(out.Paths) > 0 && a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return out, false
	}
	return out, true
}

// landFreezes apunta las ventanas sin acabar y, si se preguntó por un tronco, añade como motivo la de ese tronco que rige (la
// de todo el proyecto ya la dice la puerta de entrada). Devuelve si añadió alguno.
func (a *API) landFreezes(ctx context.Context, c caller, p store.Project, trunk string, out *landStatusJSON) bool {
	if a.freeze == nil {
		return false
	}
	windows, err := a.freeze.List(ctx, p.ID)
	if err != nil {
		out.Reasons = append(out.Reasons, landReasonJSON{Reason: "No se pudieron leer las ventanas de congelación."})
		return false
	}
	now, added := a.freeze.Now(), false
	for _, x := range windows {
		f := landFreezeJSON{Trunk: x.Trunk, StartsAt: x.Starts.UTC(), EndsAt: x.Ends.UTC(), Reason: x.Reason, Active: x.Active(now)}
		out.Freezes = append(out.Freezes, f)
		if trunk == "" || x.Trunk != trunk || !f.Active {
			continue
		}
		// Un pase solo le vale a la persona que lo abrió.
		if c.actor.IsHuman() && slices.ContainsFunc(x.Passes, func(s congelacion.Pass) bool { return s.Handle == c.actor.Handle }) {
			continue
		}
		until := f.EndsAt
		out.Reasons = append(out.Reasons, landReasonJSON{Until: &until,
			Reason: "El tronco «" + x.Trunk + "» está congelado hasta el " + congelacion.When(x.Ends) + ". Motivo: " + x.Reason})
		added = true
	}
	return added
}

// trunkExcluded añade como motivo las reglas de troncos que dejan fuera el tronco preguntado. frozen dice que la congelación
// ya se contó.
func trunkExcluded(trunk string, frozen bool, out *landStatusJSON) {
	for _, t := range out.TrunkRules {
		if len(t.Only) > 0 && !slices.Contains(t.Only, trunk) || !frozen && slices.Contains(t.Except, trunk) {
			out.Reasons = append(out.Reasons, landReasonJSON{Reason: t.Reason, Until: t.Until})
		}
	}
}

// landPaths rellena las zonas y los responsables de cada ruta. Lo que no se pueda saber se dice, no se da por libre.
func (a *API) landPaths(ctx context.Context, org store.Organization, p store.Project, q landQuery, out *landStatusJSON) error {
	if len(q.Paths) == 0 {
		return nil
	}
	for _, path := range q.Paths {
		out.Paths = append(out.Paths, landPathJSON{Path: path, Zones: []string{}})
	}
	if err := a.landOwners(ctx, org, p, out); err != nil {
		return err
	}
	if q.Trunk != "" && q.Trunk != trunks.Principal {
		out.ZonesUnknown = true // las zonas que se saben preguntar son las de principal
		return nil
	}
	pol, err := a.t.JD.ApprovalPolicy(ctx, p.JigdProject)
	if err != nil {
		out.ZonesUnknown = true
		return nil
	}
	if !pol.Enabled || len(pol.Zones) == 0 {
		return nil
	}
	for i := range out.Paths {
		zf, err := a.t.JD.ZoneFor(ctx, p.JigdProject, out.Paths[i].Path)
		if err != nil {
			out.ZonesUnknown = true
			return nil
		}
		if !zf.Held {
			continue
		}
		for _, z := range zf.Zones {
			out.Paths[i].Zones = append(out.Paths[i].Zones, z.Zone)
		}
		out.NeedsApproval = true
	}
	return nil
}

func (a *API) landOwners(ctx context.Context, org store.Organization, p store.Project, out *landStatusJSON) error {
	const unread = "no se pudo leer CODEOWNERS"
	tree, err := a.t.JD.Tree(ctx, p.JigdProject, 0, "")
	if err != nil {
		out.OwnersUnread = unread
		return nil
	}
	b, info, err := a.t.JD.ReadHead(ctx, p.JigdProject, tree.Tx, "CODEOWNERS", maxOwnersFile)
	switch {
	case jigd.IsNotFound(err):
		return nil
	case err != nil:
		out.OwnersUnread = unread
		return nil
	case int64(len(b)) < info.Size:
		out.OwnersUnread = "CODEOWNERS pesa demasiado o llegó incompleto"
		return nil
	}
	file := codeowners.Parse(string(b))
	if file.Cut {
		out.OwnersUnread = file.CutWhy
		return nil
	}
	var matched []int
	var names [][]string
	for i := range out.Paths {
		rule, found := file.Match(out.Paths[i].Path)
		if !found {
			continue
		}
		out.Paths[i].Pattern = rule.Pattern
		matched, names = append(matched, i), append(names, rule.Owners)
	}
	if len(matched) == 0 {
		return nil
	}
	owners, err := a.ownersToday(ctx, org, names...)
	if err != nil {
		return err
	}
	for k, i := range matched {
		out.Paths[i].Owners = owners[k]
	}
	return nil
}
