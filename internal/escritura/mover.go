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

	"jighub/internal/jigd"
	"jighub/internal/proposals"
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
	per, verb := 1, "mover"
	switch {
	case copyIt:
		verb = "copiar"
	case to != "":
		per = 2
	}
	switch {
	case from == "":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "Di qué archivo o carpeta: el proyecto entero no se mueve, duplica ni elimina.")
	case copyIt && to == "":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "Para duplicar di la ruta de la copia.")
	case seen > tip:
		return plan, refuse(http.StatusUnprocessableEntity, "invalid_base", "El %s que miraste no existe: el tronco va en %s.", atTx(seen), atTx(tip))
	case to == from:
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "La ruta nueva es la misma que la actual.")
	case !copyIt && strings.HasPrefix(strings.ToLower(to), strings.ToLower(from)+"/"):
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "No se puede mover «%s» dentro de sí mismo.", from)
	}
	if to != "" {
		if clean, err := CheckPath(to); err != nil || clean != to {
			msg := "La ruta nueva empieza o termina con un espacio."
			if err != nil {
				msg = err.Error()
			}
			return plan, refuse(http.StatusUnprocessableEntity, "invalid_paths", "%s", msg)
		}
	}
	tree := NewTree(jd, project, tip)
	root, ok, err := tree.Entry(ctx, from)
	switch {
	case err != nil:
		return plan, err
	case !ok:
		return plan, refuse(http.StatusNotFound, "not_found", "«%s» no está en la punta (%s). Si ya se movió, búscalo por su nombre.", from, atTx(tip))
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
				clashes = append(clashes, proposals.Clash{Path: f.Path, Why: "cambió después de " + atTx(seen)})
			}
			return plan, conflict(tip, clashes)
		}
	}
	tooMany := func(n int) error {
		why := ""
		if per == 2 {
			why = " (mover cuenta dos por archivo: el que se quita y el nuevo)"
		}
		return refuse(http.StatusUnprocessableEntity, "too_many_files",
			"«%s» tiene %d archivos y un cambio admite %d%s. No se escribió nada: hazlo por partes (una subcarpeta cada vez) o con jig.", from, n, lim.Files/per, why)
	}
	// La cuenta que trae la entrada, antes de recorrer nada.
	if plan.Dir && root.Files*per > lim.Files {
		return plan, tooMany(root.Files)
	}
	if to != "" {
		if _, taken, err := tree.Entry(ctx, to); err != nil {
			return plan, err
		} else if taken {
			return plan, refuse(http.StatusConflict, "exists", "Ya existe «%s». Elige otra ruta: %s no reemplaza nada.", to, verb)
		}
		t, err := tree.Target(ctx, to)
		if err != nil {
			return plan, err
		}
		// Cambiar solo las mayúsculas del propio nombre sí se puede: el viejo se quita en el mismo cambio.
		if t.Why != "" && (copyIt || !strings.EqualFold(to, from)) {
			return plan, refuse(http.StatusUnprocessableEntity, "invalid_paths", "No se puede escribir en «%s»: %s", to, t.Why)
		}
	}
	var bad []Problem
	var total int64
	add := func(e jigd.TreeEntry, p string) {
		if e.Kind == "symlink" {
			bad = append(bad, Problem{p, "Es un enlace simbólico: no se mueve, duplica ni elimina desde aquí; hazlo con jig."})
			return
		}
		st := MoveStep{Path: p, Size: e.Size}
		if to != "" {
			st.To = to + strings.TrimPrefix(p, from)
			if _, err := CheckPath(st.To); err != nil {
				bad = append(bad, Problem{p, "No puede quedar en «" + st.To + "»: " + err.Error()})
				return
			}
			if e.Size > lim.FileBytes {
				bad = append(bad, Problem{p, "Pesa " + strconv.FormatInt(e.Size, 10) + " bytes y cada archivo admite hasta " + strconv.FormatInt(lim.FileBytes, 10) + ": hazlo con jig."})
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
		no := refuse(http.StatusUnprocessableEntity, "invalid_paths", "No se puede entero. No se escribió nada.")
		no.Problems, no.Tip = bad, tip
		return plan, no
	case len(plan.Steps) == 0:
		return plan, refuse(http.StatusConflict, "nothing_to_change", "En «%s» no hay archivos.", from)
	case len(plan.Steps)*per > lim.Files:
		return plan, tooMany(len(plan.Steps))
	case total > lim.Bytes:
		return plan, refuse(http.StatusRequestEntityTooLarge, "too_large",
			"Un cambio admite hasta %d bytes de contenido y %s «%s» lleva %d. No se escribió nada: hazlo por partes o con jig.", lim.Bytes, verb, from, total)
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
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "Di de qué archivo.")
	case seen > tip:
		return plan, refuse(http.StatusUnprocessableEntity, "invalid_base", "El %s que miraste no existe: el tronco va en %s.", atTx(seen), atTx(tip))
	}
	e, ok, err := NewTree(jd, project, tip).Entry(ctx, path)
	switch {
	case err != nil:
		return plan, err
	case !ok:
		return plan, refuse(http.StatusNotFound, "not_found", "«%s» no está en la punta (%s). Si ya se movió, búscalo por su nombre.", path, atTx(tip))
	case e.Kind != "file":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "«%s» no es un archivo: el permiso de ejecución es de un archivo.", path)
	case e.Size > lim.FileBytes || e.Size > lim.Bytes:
		return plan, refuse(http.StatusRequestEntityTooLarge, "too_large", "«%s» pesa demasiado para cambiarle el permiso desde aquí: hazlo con jig.", path)
	}
	if seen > 0 && seen < tip {
		d, err := jd.DiffRange(ctx, project, seen, tip, path, true)
		if err != nil {
			return plan, err
		}
		if len(d.Files) > 0 {
			return plan, conflict(tip, []proposals.Clash{{Path: path, Why: "cambió después de " + atTx(seen)}})
		}
	}
	mode, _ := strconv.ParseUint(strings.TrimSpace(e.Mode), 8, 32)
	if (mode&0o111 != 0) == want {
		now := "no es ejecutable"
		if want {
			now = "ya es ejecutable"
		}
		return plan, refuse(http.StatusConflict, "nothing_to_change", "«%s» %s en %s.", path, now, atTx(tip))
	}
	plan.Steps = []MoveStep{{Path: path, Size: e.Size, Executable: &want, exec: want}}
	return plan, nil
}
