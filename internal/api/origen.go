package api

// Los cambios subidos con jig desde otro jig (jig 307). Agente, tarea, motivo, fecha y notas son los del origen y van en sus
// campos de siempre. Lo que el origen dice de sus comprobaciones va en `declared_origin`, con `state` «declared», y lo que no
// publicó, en `omitted`: aquí no se comprobó nada de eso, así que nunca cuenta como verde ni como «sin probar».

import (
	"context"
	"log/slog"
	"slices"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

const (
	stateDeclared = "declared"
	// Topes de lo declarado, que es texto ajeno: runas por orden, zonas y entradas de `omitted`.
	declaredCommandMax = 500
	declaredZonesMax   = 20
	declaredOmittedMax = 16
)

type declaredOriginJSON struct {
	ProjectID string              `json:"project_id"`
	Check     *declaredCheckJSON  `json:"check,omitempty"`
	Zones     []declaredCheckJSON `json:"zones,omitempty"`
	AgentTest *bool               `json:"agent_test,omitempty"`
	Green     string              `json:"green,omitempty"` // fast | full
}

type declaredCheckJSON struct {
	Command    string `json:"command"`
	DurationMs uint64 `json:"duration_ms"`
}

// declaredMarksJSON es lo que acompaña a un cambio subido con jig fuera de las listas del tronco: búsqueda, lo que trae una
// versión y qué le falta. Vacío si no lo es.
type declaredMarksJSON struct {
	State          string              `json:"state,omitempty"` // declared
	DeclaredOrigin *declaredOriginJSON `json:"declared_origin,omitempty"`
	Omitted        []string            `json:"omitted,omitempty"`     // lo que el origen no publicó
	Unpublished    bool                `json:"unpublished,omitempty"` // llegó sin archivos publicados
}

func (j changeJSON) marks() declaredMarksJSON {
	return declaredMarksJSON{State: j.State, DeclaredOrigin: j.DeclaredOrigin, Omitted: j.Omitted, Unpublished: j.Unpublished}
}

// declaredMarks son las marcas de esos @N de principal, que el índice da por subidos con jig: el estado va aunque jig no
// conteste.
func (a *API) declaredMarks(ctx context.Context, p store.Project, txs []uint64) map[uint64]declaredMarksJSON {
	list := make([]changeJSON, len(txs))
	for i, tx := range txs {
		list[i] = changeJSON{Tx: tx, Kind: "import"}
	}
	a.markDeclared(ctx, p, list)
	out := map[uint64]declaredMarksJSON{}
	for _, c := range list {
		m := c.marks()
		m.State = stateDeclared
		out[c.Tx] = m
	}
	return out
}

// declare pone en j lo que es de un cambio subido con jig; a otro no lo toca. El índice guarda esa historia como `import`,
// así que la clase y la reversión son las del registro.
func (j *changeJSON) declare(r jigd.Record) {
	d := r.DeclaredOrigin
	if d == nil {
		return
	}
	check := func(c jigd.DeclaredCheck) declaredCheckJSON {
		return declaredCheckJSON{Command: cutRunes(mensaje.SinCorreos(c.Command), declaredCommandMax), DurationMs: c.DurationMs}
	}
	out := &declaredOriginJSON{ProjectID: cutRunes(d.ProjectID, 100), AgentTest: d.AgentTest}
	if d.Check != nil {
		c := check(*d.Check)
		out.Check = &c
	}
	for _, z := range d.Zones[:min(len(d.Zones), declaredZonesMax)] {
		out.Zones = append(out.Zones, check(z))
	}
	if d.Green == "fast" || d.Green == "full" {
		out.Green = d.Green
	}
	j.State, j.DeclaredOrigin, j.Unpublished = stateDeclared, out, r.Unpublished()
	j.Kind, j.Reverts = r.Kind.Type, r.Kind.Of
	j.Omitted = nil
	for _, o := range r.Omitted[:min(len(r.Omitted), declaredOmittedMax)] {
		j.Omitted = append(j.Omitted, cutRunes(o, 32))
	}
}

func cutRunes(s string, limit int) string {
	if r := []rune(s); len(r) > limit {
		return string(r[:limit])
	}
	return s
}

// markDeclared pone lo declarado a los cambios de la lista que se subieron con jig. El índice no lo guarda, así
// que se pide a jig, y solo si la lista trae historia traída, que en el índice es `import`. Si jig no contesta, la lista sale
// sin ello.
func (a *API) markDeclared(ctx context.Context, p store.Project, list []changeJSON) {
	if a.t.JD == nil || p.JigdUnlinkedName != nil {
		return
	}
	at := map[uint64]int{}
	var want []uint64
	for i, c := range list {
		if c.Kind == "import" {
			at[c.Tx] = i
			want = append(want, c.Tx)
		}
	}
	slices.Sort(want)
	ctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
	defer cancel()
	for len(want) > 0 {
		lo, hi := want[0], want[len(want)-1]
		res, err := a.t.JD.LogQuery(ctx, p.JigdProject, jigd.LogQuery{To: hi, Limit: int(min(hi-lo+1, jigLogPage))})
		if err != nil {
			slog.WarnContext(ctx, "api: sin lo declarado por el origen", "proyecto", p.Slug, "error", err)
			return
		}
		if len(res.Records) == 0 {
			return
		}
		below := hi
		for _, r := range res.Records {
			below = min(below, r.Tx)
			if i, ok := at[r.Tx]; ok && r.Declared() {
				list[i].declare(r)
			}
		}
		n, _ := slices.BinarySearch(want, below)
		want = want[:n]
	}
}
