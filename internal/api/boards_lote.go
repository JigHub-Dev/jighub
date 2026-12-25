package api

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/boards"
)

type boardBulkIn struct {
	Items []string `json:"items"`
	// Action: field, close, close_not_planned, reopen, status, label, unlabel, assign, unassign, milestone, no_milestone.
	Action string `json:"action"`
	Field  string `json:"field,omitempty"` // con field: id o nombre del campo
	Value  string `json:"value,omitempty"`
	// DryRun dice qué cambiaría y qué fallaría, sin escribir nada.
	DryRun bool `json:"dry_run,omitempty"`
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
	// DryRun: no se escribió nada; changed son los que cambiarían.
	DryRun bool `json:"dry_run,omitempty"`
	// Closes, con dry_run y un valor de campo que cierra, son los issues que se cerrarían.
	Closes []string `json:"closes,omitempty"`
}

func init() {
	docs["POST /api/v1/orgs/{org}/boards/{number}/items/bulk"] = opDoc{Tag: tBoards, Summary: "Cambiar varios ítems a la vez", Perm: authz.OrgProjectCreate,
		Body: boardBulkIn{}, Resp: boardBulkOut{},
		Desc: "Hasta 200 ítems. `action`: `field` (con `field` y `value`; vacío quita el valor; una selección o iteración por id o nombre), `close`, `close_not_planned`, `reopen`, " +
			"`status` (`todo`, `doing`, `review`), `label` y `unlabel` (nombre), `assign` y `unassign` (nombre), `milestone` (título) y `no_milestone`. " +
			"Salvo `field`, cada issue pide además `project.land` en su proyecto. Un fallo en uno no detiene a los demás: `failed` dice cuáles y por qué. " +
			"Los ítems que no puedes ver no se cambian ni se cuentan. Con `dry_run` hace las mismas comprobaciones y no escribe nada: " +
			"`changed` son los que cambiarían, `failed` los que fallarían y `closes` los issues que cerraría un valor de campo. No mira los topes de escritura."}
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
	if st, agent := w.(*boardStatus); agent && in.DryRun {
		st.dry = true // un simulacro no es un cambio: no se audita (boards_edicion.go)
	}
	if len(in.Items) > boards.MaxBulk { // antes de resolver ninguna referencia
		a.failBoard(w, boards.ErrBulkMax)
		return
	}
	// Lo que no se encuentra va como uuid.Nil: no se cambia ni se cuenta, y no detiene a los demás.
	ids, err := a.itemRefs(r.Context(), c, b, in.Items)
	if err != nil {
		a.failBoard(w, err)
		return
	}
	res, err := a.Boards.BulkEdit(r.Context(), b, a.Access, c.actor, a.boardActor(c), ids, boards.BulkChange{Do: in.Action, Field: in.Field, Value: in.Value, DryRun: in.DryRun})
	if err != nil {
		a.failBoard(w, err)
		return
	}
	out := boardBulkOut{Changed: res.Done, Unchanged: res.Same, Failed: []boardBulkFailJSON{}, DryRun: in.DryRun, Closes: res.Closes}
	for _, f := range res.Failed {
		out.Failed = append(out.Failed, boardBulkFailJSON{Item: f.ID.String(), Ref: f.Ref, Error: f.Why})
	}
	ok(w, out)
}
