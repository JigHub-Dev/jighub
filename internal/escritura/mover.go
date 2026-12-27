package escritura

// Mover, renombrar o duplicar un archivo o una carpeta, o eliminar una carpeta, sin que quien lo pide tenga que mandar el
// contenido (lo que la web hace en «Renombrar o mover», «Duplicar» y «Eliminar»). Aquí se calcula qué hay que escribir y borrar; entra como cualquier otro
// envío: un solo cambio o una sola propuesta, todo o nada.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/textos"
)

// MoveStep es un archivo que se mueve o se copia (a To) o se elimina (To vacío).
type MoveStep struct {
	Path string `json:"path"`
	To   string `json:"to,omitempty"`
	Size int64  `json:"size"`
	// Executable dice cómo quedaría el permiso; solo al cambiarlo (PlanMode).
	Executable *bool `json:"executable,omitempty"`
	exec       bool
}

// MovePlan es lo que hay que hacer sobre @Tip.
type MovePlan struct {
	From, To string // To vacío: eliminar
	Tip      uint64
	Dir      bool
	Copy     bool // duplicar: From se queda
	Steps    []MoveStep
}

// PlanMove lista en @tip lo que hay en from y comprueba que se puede llevar (o, con copyIt, copiar) a to (vacío: eliminarlo). seen es el @N en el que
// miró quien lo pide (0: la punta): si from cambió entre seen y tip no se hace nada. Lo que no cabe en un cambio, o no se puede
// mover entero (enlaces), es un *Refusal.
func PlanMove(ctx context.Context, jd History, project, from, to string, copyIt bool, tip, seen uint64, lim Limits) (MovePlan, error) {
	plan := MovePlan{From: from, To: to, Tip: tip, Copy: copyIt}
	per, verb := 1, textos.RevisionUnionMoverVerbo
	switch {
	case copyIt:
		verb = textos.RevisionUnionCopiarVerbo
	case to != "":
		per = 2
	}
	switch {
	case from == "":
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionMoverQue))
	case copyIt && to == "":
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionMoverDestinoCopia))
	case seen > tip:
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid_base", says2(textos.RevisionUnionMoverNoMiraste, atTx(seen), atTx(tip)))
	case to == from:
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionMoverMisma))
	case !copyIt && strings.HasPrefix(strings.ToLower(to), strings.ToLower(from)+"/"):
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says1(textos.RevisionUnionMoverDentro, from))
	}
	if to != "" {
		if clean, err := CheckPath(to); err != nil || clean != to {
			msg := says(textos.RevisionUnionMoverNuevaEspacio)
			if err != nil {
				msg = func(ctx context.Context) string { return idioma.Mensaje(ctx, err) }
			}
			return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid_paths", msg)
		}
	}
	tree := NewTree(jd, project, tip)
	root, ok, err := tree.Entry(ctx, from)
	switch {
	case err != nil:
		return plan, err
	case !ok:
		return plan, refuseSaid(http.StatusNotFound, "not_found", says2(textos.RevisionUnionMoverNoEnPunta, from, atTx(tip)))
	}
	plan.Dir = root.Kind == "dir"
	if seen > 0 && seen < tip {
		d, err := jd.DiffRange(ctx, project, seen, tip, from, true)
		if err != nil {
			return plan, err
		}
		if len(d.Files) > 0 {
			clashes := make([]proposals.Clash, 0, min(len(d.Files), 50))
			for _, f := range d.Files[:min(len(d.Files), 50)] {
				clashes = append(clashes, proposals.Clash{Path: f.Path, Why: "cambió después de " + atTx(seen)}) // idioma: no (Clash.WhyIn lo traduce)
			}
			return plan, conflict(tip, clashes)
		}
	}
	tooMany := func(n int) error {
		return refuseSaid(http.StatusUnprocessableEntity, "too_many_files", func(ctx context.Context) string {
			most := strconv.Itoa(lim.Files / per)
			if per == 2 {
				most += textos.RevisionUnionMoverCuentaDos.T(ctx)
			}
			return textos.RevisionUnionMoverDemasiados.T(ctx, from, n, most)
		})
	}
	// La cuenta que trae la entrada, antes de recorrer nada.
	if plan.Dir && root.Files*per > lim.Files {
		return plan, tooMany(root.Files)
	}
	if to != "" {
		if _, taken, err := tree.Entry(ctx, to); err != nil {
			return plan, err
		} else if taken {
			return plan, refuseSaid(http.StatusConflict, "exists", func(ctx context.Context) string {
				return textos.RevisionUnionMoverYaExiste.T(ctx, to, verb.T(ctx))
			})
		}
		t, err := tree.Target(ctx, to)
		if err != nil {
			return plan, err
		}
		// Cambiar solo las mayúsculas del propio nombre sí se puede: el viejo se quita en el mismo cambio.
		if t.Why != "" && (copyIt || !strings.EqualFold(to, from)) {
			return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid_paths", func(ctx context.Context) string {
				return textos.RevisionUnionMoverNoEscribe.T(ctx, to, t.WhyIn(ctx))
			})
		}
	}
	var bad []Problem
	var whys []saying
	refused := func(p string, why saying) {
		bad, whys = append(bad, Problem{p, why(spanish())}), append(whys, why)
	}
	var total int64
	add := func(e jigd.TreeEntry, p string) {
		if e.Kind == "symlink" {
			refused(p, says(textos.RevisionUnionMoverEnlace))
			return
		}
		st := MoveStep{Path: p, Size: e.Size}
		if to != "" {
			st.To = to + strings.TrimPrefix(p, from)
			if _, err := CheckPath(st.To); err != nil {
				refused(p, func(ctx context.Context) string {
					return textos.RevisionUnionMoverNoPuedeQuedar.T(ctx, st.To, idioma.Mensaje(ctx, err))
				})
				return
			}
			if e.Size > lim.FileBytes {
				refused(p, says2(textos.RevisionUnionMoverPesa, e.Size, lim.FileBytes))
				return
			}
			mode, _ := strconv.ParseUint(strings.TrimSpace(e.Mode), 8, 32)
			st.exec = mode&0o111 != 0
			total += e.Size
		}
		plan.Steps = append(plan.Steps, st)
	}
	if !plan.Dir {
		add(root, from)
	} else {
		for level := []string{from}; len(level) > 0; {
			var next []string
			for _, dir := range level {
				t, err := jd.Tree(ctx, project, tip, dir)
				if err != nil {
					return plan, err
				}
				for _, e := range t.Entries {
					p := dir + "/" + e.Name
					if e.Kind == "dir" {
						next = append(next, p)
						continue
					}
					add(e, p)
				}
				if found := len(plan.Steps) + len(bad); found*per > lim.Files {
					return plan, tooMany(max(found, root.Files))
				}
			}
			level = next
		}
	}
	slices.SortFunc(plan.Steps, func(a, b MoveStep) int { return strings.Compare(a.Path, b.Path) })
	switch {
	case len(bad) > 0:
		no := refuseSaid(http.StatusUnprocessableEntity, "invalid_paths", says(textos.RevisionUnionMoverNoEntero))
		no.Problems, no.whys, no.Tip = bad, whys, tip
		return plan, no
	case len(plan.Steps) == 0:
		return plan, refuseSaid(http.StatusConflict, "nothing_to_change", says1(textos.RevisionUnionMoverVacia, from))
	case len(plan.Steps)*per > lim.Files:
		return plan, tooMany(len(plan.Steps))
	case total > lim.Bytes:
		return plan, refuseSaid(http.StatusRequestEntityTooLarge, "too_large", func(ctx context.Context) string {
			what := textos.RevisionUnionMoverDe
			if copyIt {
				what = textos.RevisionUnionCopiarDe
			}
			return textos.RevisionUnionMoverContenido.T(ctx, lim.Bytes, what.T(ctx, from), total)
		})
	}
	return plan, nil
}

// Load arma el envío: cada ruta vieja borrada (salvo al duplicar) y, si hay destino, la nueva con el contenido y el bit de ejecución de @Tip. moved son
// las rutas nuevas: su contenido ya estaba en el tronco, así que no hace falta volver a confirmar que no son claves.
func (p MovePlan) Load(ctx context.Context, jd History, project string, lim Limits) (changes []Change, moved []string, err error) {
	changes = make([]Change, 0, 2*len(p.Steps))
	for _, st := range p.Steps {
		to := st.To
		if st.Executable != nil { // solo el permiso: se escribe lo mismo en su sitio
			to = st.Path
		} else if !p.Copy {
			changes = append(changes, Change{Path: st.Path, Delete: true})
		}
		if to == "" {
			continue
		}
		data, _, err := jd.ReadFile(ctx, project, p.Tip, st.Path, lim.FileBytes+1)
		if err != nil {
			return nil, nil, err
		}
		changes = append(changes, Change{Path: to, Content: data, Executable: st.exec, ExactMode: true})
		moved = append(moved, to)
	}
	return changes, moved, nil
}

// PlanMode comprueba que se puede dejar el archivo path con el permiso de ejecución want. seen es como en PlanMove.
func PlanMode(ctx context.Context, jd History, project, path string, want bool, tip, seen uint64, lim Limits) (MovePlan, error) {
	plan := MovePlan{From: path, Tip: tip}
	switch {
	case path == "":
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says(textos.RevisionUnionModoQue))
	case seen > tip:
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid_base", says2(textos.RevisionUnionMoverNoMiraste, atTx(seen), atTx(tip)))
	}
	e, ok, err := NewTree(jd, project, tip).Entry(ctx, path)
	switch {
	case err != nil:
		return plan, err
	case !ok:
		return plan, refuseSaid(http.StatusNotFound, "not_found", says2(textos.RevisionUnionMoverNoEnPunta, path, atTx(tip)))
	case e.Kind != "file":
		return plan, refuseSaid(http.StatusUnprocessableEntity, "invalid", says1(textos.RevisionUnionModoNoArchivo, path))
	case e.Size > lim.FileBytes || e.Size > lim.Bytes:
		return plan, refuseSaid(http.StatusRequestEntityTooLarge, "too_large", says1(textos.RevisionUnionModoPesa, path))
	}
	if seen > 0 && seen < tip {
		d, err := jd.DiffRange(ctx, project, seen, tip, path, true)
		if err != nil {
			return plan, err
		}
		if len(d.Files) > 0 {
			return plan, conflict(tip, []proposals.Clash{{Path: path, Why: "cambió después de " + atTx(seen)}}) // idioma: no (Clash.WhyIn lo traduce)
		}
	}
	mode, _ := strconv.ParseUint(strings.TrimSpace(e.Mode), 8, 32)
	if (mode&0o111 != 0) == want {
		now := textos.RevisionUnionModoNoEs
		if want {
			now = textos.RevisionUnionModoYaEs
		}
		return plan, refuseSaid(http.StatusConflict, "nothing_to_change", says2(now, path, atTx(tip)))
	}
	plan.Steps = []MoveStep{{Path: path, Size: e.Size, Executable: &want, exec: want}}
	return plan, nil
}
