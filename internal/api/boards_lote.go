package api

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

type boardBulkIn struct {
	Items []string `json:"items"`
	// Action: field, close, close_not_planned, reopen, status, label, unlabel, assign, unassign, milestone, no_milestone.
	Action string `json:"action"`
	Field  string `json:"field,omitempty"` // con field: id o nombre del campo
	Value  string `json:"value,omitempty"`
}

type boardBulkFailJSON struct {
	Item  string `json:"item"`
	Ref   string `json:"ref"`
	Error string `json:"error"`
}

type boardBulkOut struct {
	Changed   int                 `json:"changed"`
	Unchanged int                 `json:"unchanged"`
	Failed    []boardBulkFailJSON `json:"failed"`
}

func init() {
	docs["POST /api/v1/orgs/{org}/boards/{number}/items/bulk"] = opDoc{Tag: tBoards, Summary: "Cambiar varios ítems a la vez", Perm: authz.OrgProjectCreate,
		Body: boardBulkIn{}, Resp: boardBulkOut{},
		Desc: "Hasta 200 ítems. `action`: `field` (con `field` y `value`; vacío quita el valor; una selección o iteración por id o nombre), `close`, `close_not_planned`, `reopen`, " +
			"`status` (`todo`, `doing`, `review`), `label` y `unlabel` (nombre), `assign` y `unassign` (nombre), `milestone` (título) y `no_milestone`. " +
			"Salvo `field`, cada issue pide además `project.land` en su proyecto. Un fallo en uno no detiene a los demás: `failed` dice cuáles y por qué. " +
			"Los ítems que no puedes ver no se cambian ni se cuentan."}
}

// boardItemsBulk aplica un cambio a varios ítems (boards.Service.BulkEdit, el mismo que la web).
func (a *boardAPI) boardItemsBulk(w http.ResponseWriter, r *http.Request, c caller) {
	_, b, good := a.boardEditor(w, r, c)
	if !good {
		return
	}
	var in boardBulkIn
	if !a.decodeBody(w, r, &in) {
		return
	}
	ids := make([]uuid.UUID, 0, len(in.Items))
	for _, v := range in.Items {
		id, err := uuid.Parse(v)
		if err != nil {
			a.failBoard(w, boards.ErrItem)
			return
		}
		ids = append(ids, id)
	}
	res, err := a.Boards.BulkEdit(r.Context(), b, a.Access, c.actor, a.boardActor(c), ids, boards.BulkChange{Do: in.Action, Field: in.Field, Value: in.Value})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := boardBulkOut{Changed: res.Done, Unchanged: res.Same, Failed: []boardBulkFailJSON{}}
	for _, f := range res.Failed {
		out.Failed = append(out.Failed, boardBulkFailJSON{Item: f.ID.String(), Ref: f.Ref, Error: f.Why})
	}
	ok(w, out)
}
