package api

// `POST /api/v1/projects/{org}/{project}/move`: mover, renombrar o duplicar un archivo o una carpeta, eliminar una carpeta, o
// cambiar el permiso de ejecución de un archivo, con una llamada y sin mandar el contenido (docs/diseno/ESCRIBIR-POR-API.md). Calcula qué hay que escribir y entrega el envío a commit
// (commits.go), que decide todo lo demás.

import (
	"encoding/json"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/escritura"
)

type moveIn struct {
	Path string `json:"path"`
	// To es la ruta nueva; termina en «/» para meterlo en esa carpeta sin cambiarle el nombre. Sin To hay que decir delete.
	To     string `json:"to,omitempty"`
	Delete bool   `json:"delete,omitempty"`
	// Copy duplica en vez de mover: `path` se queda y `to` es la copia.
	Copy bool `json:"copy,omitempty"`
	// Executable pone o quita el permiso de ejecución del archivo `path`, sin `to` ni `delete`.
	Executable *bool `json:"executable,omitempty"`
	// BaseTx es el @N en el que se miró el tronco; sin él, la punta.
	BaseTx          uint64 `json:"base_tx,omitempty"`
	Motive          string `json:"motive,omitempty"`
	Notes           string `json:"notes,omitempty"`
	AllowMassDelete bool   `json:"allow_mass_delete,omitempty"`
	// Replace: como en /commits.
	Replace []string `json:"replace,omitempty"`
	// DryRun solo dice qué cambiaría: no escribe.
	DryRun bool `json:"dry_run,omitempty"`
}

// moveOut es lo de un envío y, con `dry_run`, lo que cambiaría.
type moveOut struct {
	commitOut
	Changes []escritura.MoveStep `json:"changes,omitempty"`
}

func (a *API) movePaths(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Antes de leer nada; commit vuelve a mirarlo todo.
	direct := a.writesDirect(r.Context(), c, p)
	if !direct && !a.can(r.Context(), c, authz.ProjectPropose, p) {
		a.deny(w, r, c, authz.ProjectPropose, "project", p.ID.String())
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no puede escribir archivos por la API ahora mismo.")
		return
	}
	var in moveIn
	if !decodeBody(w, r, &in) {
		return
	}
	from, good := cleanPath(strings.TrimSuffix(in.Path, "/"))
	if !good || from == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `path`: la ruta de un archivo o de una carpeta.")
		return
	}
	mode := in.Executable != nil
	if mode && (in.To != "" || in.Delete || in.Copy) || !mode && ((in.To == "") != in.Delete || in.Copy && in.Delete) {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Di `to` (la ruta nueva), `delete: true` o `executable`, una de las tres. `copy` va con `to`.")
		return
	}
	to := in.To
	if strings.HasSuffix(to, "/") {
		to += path.Base(from)
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	lr, err := a.t.JD.Log(r.Context(), p.JigdProject, 0, 0, 1)
	if err != nil {
		a.failJD(w, err)
		return
	}
	limits, err := a.t.JD.LandLimits(r.Context())
	if err != nil {
		a.failJD(w, err)
		return
	}
	lim := escritura.LimitsFor(limits, direct)
	var plan escritura.MovePlan
	if mode {
		plan, err = escritura.PlanMode(r.Context(), a.t.JD, p.JigdProject, from, *in.Executable, lr.Tip, in.BaseTx, lim)
	} else {
		plan, err = escritura.PlanMove(r.Context(), a.t.JD, p.JigdProject, from, to, in.Copy, lr.Tip, in.BaseTx, lim)
	}
	if err != nil {
		a.failCommit(w, r, c, p, in.BaseTx, direct, err)
		return
	}
	if in.DryRun {
		_ = json.NewEncoder(w).Encode(moveOut{commitOut: commitOut{BaseTx: plan.Tip, Files: len(plan.Steps), DryRun: true}, Changes: plan.Steps})
		return
	}
	// Lo que se escribe pasa por memoria: se aparta antes de leerlo (lo que se elimina no se lee).
	if (to != "" || mode) && !a.more(w, readMemory+4*lim.Bytes, readMemory) {
		return
	}
	changes, moved, err := plan.Load(r.Context(), a.t.JD, p.JigdProject, lim)
	if err != nil {
		a.failJD(w, err)
		return
	}
	motive := moveMotive(in.Motive, from, to, plan.Dir, in.Copy)
	if mode && strings.TrimSpace(in.Motive) == "" {
		motive = modeMotive(from, *in.Executable)
	}
	out := commitFor(plan.Tip, motive, changes...)
	out.Notes, out.AllowSecrets, out.AllowMassDelete, out.Replace = in.Notes, moved, in.AllowMassDelete, in.Replace
	a.commitBuilt(w, r, c, out)
}

// modeMotive es el motivo de un cambio de permiso sin motivo dado.
func modeMotive(file string, executable bool) string {
	verb := "Quitar el permiso de ejecución a "
	if executable {
		verb = "Hacer ejecutable "
	}
	if m := verb + file; utf8.RuneCountInString(m) <= escritura.MaxMotive {
		return m
	}
	return "Cambiar el permiso de ejecución"
}

// moveMotive es el motivo dado o, sin él, uno que cabe siempre.
func moveMotive(given, from, to string, dir, copyIt bool) string {
	if m := strings.TrimSpace(given); m != "" {
		return m
	}
	long := "Eliminar " + from
	short := "Eliminar un archivo o una carpeta"
	if to != "" {
		verb := "Mover "
		if path.Dir(from) == path.Dir(to) {
			verb = "Renombrar "
		}
		long, short = verb+from+" a "+to, verb+path.Base(from)+" a "+path.Base(to)
		if copyIt {
			long, short = "Duplicar "+from+" en "+to, "Duplicar "+path.Base(from)+" en "+path.Base(to)
		}
	} else if dir {
		long = "Eliminar la carpeta " + from
	}
	for _, m := range []string{long, short} {
		if utf8.RuneCountInString(m) <= escritura.MaxMotive {
			return m
		}
	}
	return "Mover, duplicar o eliminar archivos"
}
