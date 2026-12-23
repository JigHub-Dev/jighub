package api

// Lo que dejaron en jig las importaciones que no terminaron, por la API: /api/v1/instance/import-leftovers, lo mismo que
// /admin/importaciones y `jighub admin importaciones`. Quitar un apunte no borra nada en jig. Solo para quien administra.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/onboarding"
)

const instanceLeftoversPath = "/api/v1/instance/import-leftovers"

// ImportLeftoverTools es lo que la web le presta a la API, que es quien tiene la base.
type ImportLeftoverTools struct {
	List   func(context.Context) ([]onboarding.Leftover, error)
	Forget func(context.Context, uuid.UUID) (string, error)
}

// SetImportLeftovers conecta los apuntes; sin ellos las rutas contestan 503.
func (a *API) SetImportLeftovers(t ImportLeftoverTools) { a.leftovers = t }

type importLeftoverJSON struct {
	ID         string    `json:"id"`
	JigProject string    `json:"jig_project"`
	Requested  time.Time `json:"requested_at"`
	Why        string    `json:"why,omitempty"` // por qué no se borró la última vez
}

type importLeftoversJSON struct {
	Leftovers []importLeftoverJSON `json:"leftovers"`
}

type forgottenLeftoverJSON struct {
	JigProject string `json:"jig_project"` // si sigue en jig y sobra, hay que borrarlo allí
}

func (a *API) registerImportLeftovers() {
	a.handle("GET "+instanceLeftoversPath, a.need(a.importLeftoversList))
	a.handle("DELETE "+instanceLeftoversPath+"/{id}", a.need(a.importLeftoverForget))
}

// importLeftoversOperator pasa a quien administra la instalación; con false ya respondió.
func (a *API) importLeftoversOperator(w http.ResponseWriter, r *http.Request, c caller, write bool) bool {
	if !a.instanceOwner(r.Context(), c) {
		a.deny(w, r, c, authz.InstanceManage, "instance", "import-leftovers")
		return false
	}
	if a.leftovers.List == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no maneja las importaciones por la API.")
		return false
	}
	w.Header().Set("Cache-Control", "no-store")
	return !write || a.accountsReady(w)
}

func (a *API) importLeftoversList(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.importLeftoversOperator(w, r, c, false) {
		return
	}
	rows, err := a.leftovers.List(r.Context())
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las importaciones.")
		return
	}
	out := importLeftoversJSON{Leftovers: []importLeftoverJSON{}}
	for _, l := range rows {
		out.Leftovers = append(out.Leftovers, importLeftoverJSON{ID: l.ImportID.String(), JigProject: l.JigdProject, Requested: l.Requested.UTC(), Why: l.Why})
	}
	ok(w, out)
}

func (a *API) importLeftoverForget(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.importLeftoversOperator(w, r, c, true) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay nada apuntado con ese identificador.")
		return
	}
	name, err := a.d.Accounts.AdminForgetLeftover(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, id.String(), func() (string, error) {
		return a.leftovers.Forget(r.Context(), id)
	})
	switch {
	case errors.Is(err, onboarding.ErrNoLeftover):
		fail(w, http.StatusNotFound, "not_found", "No hay nada apuntado con ese identificador.")
	case errors.Is(err, onboarding.ErrLeftoverBusy):
		fail(w, http.StatusConflict, "conflict", "El alta sigue en marcha o se está deshaciendo ahora: espera y vuelve a mirar.")
	case err != nil:
		a.failAccounts(w, err)
	default:
		ok(w, forgottenLeftoverJSON{JigProject: name})
	}
}
