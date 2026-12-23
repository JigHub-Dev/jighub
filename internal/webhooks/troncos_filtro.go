package webhooks

// El filtro por tronco de un webhook (docs/WEBHOOKS.md). Solo acota los eventos que pasan en un tronco; un issue, una
// propuesta o una conversación llegan igual. Se lee del cuerpo ya armado: un evento sin `data.trunk` es de `principal`.

import (
	"encoding/json"
	"path"
	"regexp"
	"slices"
	"strings"
)

// principalTrunk es el nombre con el que se filtra el tronco principal.
const principalTrunk = "principal"

var trunkFilterRE = regexp.MustCompile(`^[a-z0-9*?][a-z0-9._/*?-]{0,63}$`)

// CleanTrunks deja un filtro como se guarda, o ErrTrunks. Cada entrada es un nombre o un patrón de path.Match: `*` no
// cruza `/`, así que los de `release/1.x` se piden con `release/*`.
func CleanTrunks(in []string) ([]string, error) {
	out := []string{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		if t == "" || slices.Contains(out, t) {
			continue
		}
		if _, err := path.Match(t, ""); err != nil || !trunkFilterRE.MatchString(t) {
			return nil, ErrTrunks
		}
		out = append(out, t)
	}
	if len(out) > MaxTrunkFilters {
		return nil, ErrTrunks
	}
	return out, nil
}

// eventTrunk dice en qué tronco pasó un evento; false si no es de ninguno en particular (entonces el filtro no lo toca).
func eventTrunk(typ string, payload []byte) (string, bool) {
	switch typ {
	case LandCreated, HistoryUploaded, VerifyGreen, VerifyRed, IncidentOpened, IncidentClosed, Revert, ReviewConcern,
		ApprovalPending, ApprovalDecided, CheckReported, ReleasePublished, ReleaseWithdrawn, ReleaseRestored, ReleaseEdited,
		FreezeCreated, FreezeEnded, TrunkLand, TrunkGreen, TrunkRed, TrunkCreated, TrunkClosed, MarkerCreated, MarkerMoved,
		MarkerDeleted:
	default:
		return "", false
	}
	var e struct {
		Data struct {
			Trunk string `json:"trunk"`
			Name  string `json:"name"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &e); err != nil {
		return "", false // no saberlo no puede esconder un aviso
	}
	switch {
	case typ == TrunkCreated || typ == TrunkClosed:
		return e.Data.Name, e.Data.Name != ""
	case e.Data.Trunk != "":
		return e.Data.Trunk, true
	case typ == FreezeCreated || typ == FreezeEnded: // sin tronco, congela el proyecto entero
		return "", false
	}
	return principalTrunk, true
}

// TrunksMatch dice si con ese filtro se recibe el evento.
func TrunksMatch(filter []string, typ string, payload []byte) bool {
	if len(filter) == 0 {
		return true
	}
	trunk, scoped := eventTrunk(typ, payload)
	if !scoped {
		return true
	}
	return slices.ContainsFunc(filter, func(p string) bool {
		ok, err := path.Match(p, trunk)
		return ok || err != nil
	})
}
