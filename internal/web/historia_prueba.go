package web

// La historia de una prueba (internal/historiaprueba), a la que se llega pulsando su nombre. Mismos permisos que Verificación;
// los avisos de reparación, solo para miembros.

import (
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"jighub/internal/authz"
	"jighub/internal/historiaprueba"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// TestHistoryVM es el dato de la pantalla de una prueba.
type TestHistoryVM struct {
	Page
	H historiaprueba.Historia
	// OwnerName: quién tomó el incidente abierto que la nombra.
	OwnerName string
	CanClaim  bool
	Repairs   []jigd.RepairNotice
}

// testHref es la historia de una prueba. El nombre va en la consulta porque puede llevar «/» y espacios.
func testHref(base, name string) string {
	return base + "/verificacion/prueba?nombre=" + url.QueryEscape(name)
}

// testStatus dice en una etiqueta y una frase cómo está la prueba.
func testStatus(status string) (kind, label, detail string) {
	switch status {
	case historiaprueba.Falla:
		return "peligro", "falla ahora", "Hay algo abierto que la nombra, o la corrida más nueva la vio fallar."
	case historiaprueba.EnRacha:
		return "aviso", "falló desde el último verde", "La corrida más nueva no la nombra."
	case historiaprueba.SinRojo:
		return "neutro", "nada rojo la nombra", "jig la recuerda de antes."
	}
	return "neutro", "sin datos", "Nada de lo que jig guarda la nombra. No quiere decir que no haya fallado nunca."
}

func (s *Server) testHistoryPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	name := r.URL.Query().Get("nombre")
	if !historiaprueba.NombreValido(name) {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	p := ref.Project
	pg, err := s.projectPage(ctx, ref, u, "verificacion", "Historia de una prueba",
		Crumb{Label: "Verificación", Href: ref.Base() + "/verificacion"}, Crumb{Label: "Prueba"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	racha, err := memo(s.cache, "racha:"+jigKey(p), 10*time.Second, func() (historiaprueba.Racha, error) {
		return historiaprueba.LeerRacha(ctx, s.jd, p.JigdProject)
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := TestHistoryVM{Page: pg, H: historiaprueba.Armar(name, v, racha)}
	if list := vm.H.Incidentes; len(list) > 0 && list[0].Sigue {
		if o, err := s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: list[0].ID}); err == nil {
			vm.OwnerName = o.DisplayName
		} else {
			vm.CanClaim = u != nil && s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p))
		}
	}
	if s.isMember(ctx, p, u) {
		if _, list, err := s.jd.RepairNotices(ctx, p.JigdProject); err == nil {
			vm.Repairs = historiaprueba.Reparaciones(list, name)
		} else {
			slog.DebugContext(ctx, "historia de una prueba sin los avisos de reparación", "proyecto", p.Slug, "error", err)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.H.Reversiones, func(r *jigd.Revert) *string { return &r.Motive })...)
	s.render(w, r, http.StatusOK, testHistoryView(vm))
}
