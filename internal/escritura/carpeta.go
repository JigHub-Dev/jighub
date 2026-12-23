package escritura

// Restaurar una carpeta como estaba en un @N (docs/diseno/RESTAURAR-Y-COMPARAR.md). Aquí se calcula qué hay que escribir y
// borrar; entra como cualquier otro envío (un solo cambio o una sola propuesta, todo o nada, con las mismas comprobaciones).

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

// History es lo que se lee de jig para saber qué cambió una carpeta entre dos @N (jigd.Client).
type History interface {
	Lister
	DiffRange(ctx context.Context, project string, from, to uint64, path string, stat bool) (jigd.Diff, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Lo que le pasa a un archivo al restaurar su carpeta.
const (
	FolderChange   = "change"   // vuelve a su contenido (o a su permiso de ejecución) de entonces
	FolderRecreate = "recreate" // hoy no está en esa ruta: vuelve
	FolderDelete   = "delete"   // entonces no estaba en esa ruta: se borra
)

// FolderStep es un archivo que la restauración toca.
type FolderStep struct {
	Path   string `json:"path"`
	Action string `json:"action"`
	// Moved es la otra ruta de un archivo que se movió: a dónde fue (`recreate`) o de dónde vino (`delete`).
	Moved string `json:"moved,omitempty"`
	// Size es lo que pesa la versión de entonces; 0 en un borrado.
	Size int64 `json:"size,omitempty"`
	exec bool
}

// FolderPlan es lo que hay que hacer para dejar Dir como estaba en @At, escrito sobre @Tip.
type FolderPlan struct {
	Dir     string
	At, Tip uint64
	// From es el tronco del que se toma @At cuando no es principal; lo que se escribe va siempre a principal.
	From  string
	Steps []FolderStep
}

// Crossed es History más el diff entre dos troncos, para traer una carpeta de otro (jigd.Client).
type Crossed interface {
	History
	StatHead(ctx context.Context, project string, tx any, path string, limit int) (jigd.Diff, error)
}

// Point escribe el @N de un tronco como se le dice a la persona: `@12` en principal y `v1@3` en otro.
func Point(trunk string, n uint64) string {
	if trunk == "" || trunk == jigd.Principal {
		return atTx(n)
	}
	return trunk + atTx(n)
}

// PlanFolderFrom es PlanFolder tomando la carpeta como está en from@at. El tronco y que at exista en él los comprueba quien
// llama; tip y seen son de principal. ctx no lleva tronco.
func PlanFolderFrom(ctx context.Context, jd Crossed, project, dir, from string, at, tip, seen uint64, lim Limits) (FolderPlan, error) {
	if from == "" || from == jigd.Principal {
		return PlanFolder(ctx, jd, project, dir, at, tip, seen, lim)
	}
	return planFolder(ctx, jd, project, FolderPlan{Dir: dir, At: at, Tip: tip, From: from}, seen, lim, func() (jigd.Diff, error) {
		d, err := jd.StatHead(ctx, project, from+atTx(at)+".."+jigd.Principal+atTx(tip), dir, lim.Files+1)
		if err == nil && d.Matching > lim.Files {
			return d, refuse(http.StatusUnprocessableEntity, "too_many_files",
				"Entre %s y la punta difieren %d archivos de «%s» y un cambio admite hasta %d. No se escribió nada: trae una subcarpeta cada vez.", Point(from, at), d.Matching, dir, lim.Files)
		}
		return d, err
	})
}

func atTx(n uint64) string { return "@" + strconv.FormatUint(n, 10) }

// PlanFolder compara dir en @at y en @tip. seen es el @N en el que miró quien restaura (0: no miró): si la carpeta cambió entre
// seen y tip no se hace nada. Lo que no se puede restaurar entero (topes, enlaces, jig.toml) es un *Refusal y no se hace nada.
func PlanFolder(ctx context.Context, jd History, project, dir string, at, tip, seen uint64, lim Limits) (FolderPlan, error) {
	return planFolder(ctx, jd, project, FolderPlan{Dir: dir, At: at, Tip: tip}, seen, lim, func() (jigd.Diff, error) {
		if at >= tip {
			return jigd.Diff{}, nil
		}
		return jd.DiffRange(ctx, project, at, tip, dir, true)
	})
}

// planFolder arma el plan; changed es lo que difiere de @At a la punta de principal.
func planFolder(ctx context.Context, jd History, project string, plan FolderPlan, seen uint64, lim Limits, changed func() (jigd.Diff, error)) (FolderPlan, error) {
	dir, at, tip := plan.Dir, plan.At, plan.Tip
	point := Point(plan.From, at)
	// Lo de entonces se lee en su tronco; lo de ahora, en principal.
	thenCtx := jigd.WithTrunk(ctx, plan.From)
	switch {
	case dir == "":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "Di qué carpeta: el proyecto entero no se restaura de una vez.")
	case at == 0 || plan.From == "" && at > tip:
		return plan, refuse(http.StatusNotFound, "not_found", "Ese cambio todavía no existe: el tronco va en %s.", atTx(tip))
	case seen > tip:
		return plan, refuse(http.StatusUnprocessableEntity, "invalid_base", "El %s que miraste no existe: el tronco va en %s.", atTx(seen), atTx(tip))
	}
	then, now := NewTree(jd, project, at), NewTree(jd, project, tip)
	old, ok, err := then.Entry(thenCtx, dir)
	switch {
	case err != nil:
		return plan, err
	case !ok:
		return plan, refuse(http.StatusNotFound, "not_found", "La carpeta «%s» no existe en %s.", dir, point)
	case old.Kind != "dir":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "En %s «%s» no era una carpeta.", point, dir)
	}
	cur, ok, err := now.Entry(ctx, dir)
	switch {
	case err != nil:
		return plan, err
	case ok && cur.Kind != "dir":
		return plan, refuse(http.StatusUnprocessableEntity, "invalid", "Ahora «%s» no es una carpeta: no se reemplaza.", dir)
	}
	if seen > 0 && seen < tip {
		d, err := jd.DiffRange(ctx, project, seen, tip, dir, true)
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
	diff, err := changed()
	if err != nil {
		return plan, err
	}
	plan.Steps = folderSteps(dir, diff.Files)
	// Los topes, antes de mirar archivo por archivo.
	if len(plan.Steps) > lim.Files {
		return plan, refuse(http.StatusUnprocessableEntity, "too_many_files",
			"Desde %s cambiaron %d archivos de «%s» y un cambio admite hasta %d. No se escribió nada: restaura una subcarpeta cada vez.", point, len(plan.Steps), dir, lim.Files)
	}
	var bad []Problem
	var total int64
	kept := plan.Steps[:0]
	for _, st := range plan.Steps {
		if protected(st.Path) {
			bad = append(bad, Problem{st.Path, "jig.toml no se restaura con su carpeta: cámbialo en el editor de la web o con jig."})
			continue
		}
		e, inNow, err := now.Entry(ctx, st.Path)
		if err != nil {
			return plan, err
		}
		if inNow && e.Kind == "symlink" {
			bad = append(bad, Problem{st.Path, "Hoy es un enlace simbólico: no se escribe encima ni se borra desde aquí."})
			continue
		}
		if st.Action == FolderDelete {
			if inNow && e.Kind == "dir" { // una carpeta vacía: no hay archivo que borrar
				continue
			}
			kept = append(kept, st)
			continue
		}
		was, inThen, err := then.Entry(thenCtx, st.Path)
		if err != nil {
			return plan, err
		}
		if !inThen || was.Kind == "dir" { // una carpeta vacía: un cambio no la crea
			continue
		}
		if was.Kind == "symlink" {
			bad = append(bad, Problem{st.Path, "En " + point + " era un enlace simbólico: no se puede volver a crear desde aquí."})
			continue
		}
		t, err := now.Target(ctx, st.Path)
		if err != nil {
			return plan, err
		}
		if t.Why != "" && t.SameButCase == "" {
			bad = append(bad, Problem{st.Path, t.Why})
			continue
		}
		if was.Size > lim.FileBytes {
			bad = append(bad, Problem{st.Path, "Pesa " + strconv.FormatInt(was.Size, 10) + " bytes y cada archivo admite hasta " + strconv.FormatInt(lim.FileBytes, 10) + "."})
			continue
		}
		mode, _ := strconv.ParseUint(strings.TrimSpace(was.Mode), 8, 32)
		st.Size, st.exec = was.Size, mode&0o111 != 0
		total += was.Size
		kept = append(kept, st)
	}
	plan.Steps = kept
	switch {
	case len(bad) > 0:
		no := refuse(http.StatusUnprocessableEntity, "invalid_paths", "La carpeta no se puede restaurar entera. No se escribió nada.")
		no.Problems, no.Tip = bad, tip
		return plan, no
	case total > lim.Bytes:
		return plan, refuse(http.StatusRequestEntityTooLarge, "too_large",
			"Un cambio admite hasta %d bytes de contenido y restaurar «%s» lleva %d. No se escribió nada: restaura una subcarpeta cada vez.", lim.Bytes, dir, total)
	case len(plan.Steps) == 0:
		return plan, refuse(http.StatusConflict, "nothing_to_restore", "La carpeta «%s» ya está como en %s: no hay nada que restaurar.", dir, point)
	}
	return plan, nil
}

// folderSteps da la vuelta a lo que cambió de @at a la punta. Un movimiento que cruza la carpeta solo toca el lado de dentro.
func folderSteps(dir string, files []jigd.FileDiff) []FolderStep {
	inside := func(p string) bool { return strings.HasPrefix(p, dir+"/") }
	var out []FolderStep
	add := func(path, action, moved string) {
		if inside(path) {
			out = append(out, FolderStep{Path: path, Action: action, Moved: moved})
		}
	}
	for _, f := range files {
		switch f.Op {
		case "add":
			add(f.Path, FolderDelete, "")
		case "delete":
			add(f.Path, FolderRecreate, "")
		case "rename":
			add(f.Path, FolderDelete, f.OldPath)
			add(f.OldPath, FolderRecreate, f.Path)
		default:
			add(f.Path, FolderChange, "")
		}
	}
	slices.SortFunc(out, func(a, b FolderStep) int { return strings.Compare(a.Path, b.Path) })
	return out
}

// Load lee de @At lo que hay que escribir. El resultado es el `Changes` de un envío sobre @Tip.
func (p FolderPlan) Load(ctx context.Context, jd History, project string, lim Limits) ([]Change, error) {
	out := make([]Change, 0, len(p.Steps))
	for _, st := range p.Steps {
		if st.Action == FolderDelete {
			out = append(out, Change{Path: st.Path, Delete: true})
			continue
		}
		data, _, err := jd.ReadFile(jigd.WithTrunk(ctx, p.From), project, p.At, st.Path, lim.FileBytes+1)
		if err != nil {
			return nil, err
		}
		out = append(out, Change{Path: st.Path, Content: data, Executable: st.exec, ExactMode: true})
	}
	return out, nil
}
