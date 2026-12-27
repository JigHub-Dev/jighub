package web

// «Importaciones» en la administración: lo que dejaron en jig las importaciones que no terminaron (onboarding/atascadas.go),
// lo mismo que `jighub admin importaciones`.

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/api"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		s.api.SetImportLeftovers(api.ImportLeftoverTools{ // /api/v1/instance/import-leftovers
			List: func(ctx context.Context) ([]onboarding.Leftover, error) { return onboarding.Leftovers(ctx, s.pool) },
			Forget: func(ctx context.Context, id uuid.UUID) (string, error) {
				return onboarding.ForgetLeftover(ctx, s.pool, id)
			},
		})
		g.HandleFunc("GET /admin/importaciones", s.adminOnly(s.adminImports))
		g.HandleFunc("POST /admin/importaciones/{id}/olvidar", s.adminOnly(s.adminForgetImport))
	})
}

func (s *Server) adminImports(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	rows, err := onboarding.Leftovers(r.Context(), s.pool)
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, vadmin.AdminImportsPage(vadmin.AdminImportsVM{Page: s.adminPage(w, r, u, textos.OrgAImports.T(r.Context()), textos.OrgAImports.T(r.Context())), Rows: rows}))
}

// leftoverError deja los errores de onboarding como mensaje para quien administra.
func leftoverError(ctx context.Context, err error) error {
	if errors.Is(err, onboarding.ErrNoLeftover) || errors.Is(err, onboarding.ErrLeftoverBusy) {
		return errString(vbase.Capitalize(idioma.Mensaje(ctx, err)) + ".")
	}
	return err
}

func (s *Server) adminForgetImport(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	const back = "/admin/importaciones"
	if formVal(r, "confirmar") != "si" {
		rows, err := onboarding.Leftovers(r.Context(), s.pool)
		if err != nil {
			s.adminFail(w, r, err)
			return
		}
		i := slices.IndexFunc(rows, func(l onboarding.Leftover) bool { return l.ImportID == id })
		if i < 0 {
			s.finish(w, r, back, leftoverError(r.Context(), onboarding.ErrNoLeftover), "")
			return
		}
		vm := vadmin.AdminImportsVM{Page: s.adminPage(w, r, u, textos.OrgARemoveRecord.T(r.Context()), textos.OrgAImports.T(r.Context())), Confirm: &rows[i]}
		s.render(w, r, http.StatusOK, vadmin.AdminImportsPage(vm))
		return
	}
	name, err := s.accounts.AdminForgetLeftover(r.Context(), c, id.String(), func() (string, error) {
		return onboarding.ForgetLeftover(r.Context(), s.pool, id)
	})
	s.finish(w, r, back, leftoverError(r.Context(), err), textos.OrgARecordRemoved.T(r.Context(), name))
}
