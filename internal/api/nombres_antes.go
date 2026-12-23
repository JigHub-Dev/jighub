package api

// GET …/former-names?path=&ref= — cómo se llamaba antes un archivo de principal (autoria.FormerNames).

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/jigd"
)

type formerNameJSON struct {
	Tx   uint64 `json:"tx"` // el @N en que cambió de nombre
	From string `json:"from"`
	To   string `json:"to"`
}

type formerNamesJSON struct {
	Path  string           `json:"path"`
	Tx    uint64           `json:"tx"`
	Names []formerNameJSON `json:"names"` // del más nuevo al más viejo
	// Truncated: se llegó al tope de renombres y puede haber nombres anteriores.
	Truncated bool `json:"truncated,omitempty"`
}

func init() {
	docs["GET "+projectGroup+"/former-names"] = opDoc{Tag: tCodigo, Summary: "Cómo se llamaba antes un archivo", Public: true, Perm: authz.ProjectRead, Resp: formerNamesJSON{},
		Query: []Param{{Name: "path", In: "query", Type: "string", Required: true, Desc: "Ruta de un archivo de principal."}, pRef},
		Desc:  "Los renombres que llevaron hasta esa ruta, como mucho 10. La historia de cada nombre de antes se pide con su ruta y `ref` anterior a `tx`."}
}

func (a *API) formerNames(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rel, valid := cleanPath(r.URL.Query().Get("path"))
	if !valid || rel == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path: la ruta de un archivo.")
		return
	}
	ref, fixed, good := refParam(w, r)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	tip, good := a.pathIndexReady(w, r.Context(), p)
	if !good {
		return
	}
	if fixed && ref < tip {
		tip = ref
	}
	found, err := autoria.FormerNames(r.Context(), a.d.Q, p.ID, rel, tip, func(ctx context.Context, tx uint64, path string) (jigd.Diff, error) {
		return a.t.JD.DiffPath(ctx, p.JigdProject, tx, path)
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "api: nombres de antes de un archivo", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	out := formerNamesJSON{Path: rel, Tx: tip, Names: []formerNameJSON{}, Truncated: len(found) >= autoria.MaxRenames}
	for _, x := range found {
		out.Names = append(out.Names, formerNameJSON(x))
	}
	ok(w, out)
}
