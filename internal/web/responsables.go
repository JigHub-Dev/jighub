package web

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/autoria"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
)

// esAgente dice si el usuario es la cuenta de un agente.
func (s *Server) esAgente(ctx context.Context, handle string) bool {
	a, err := s.q.GetUserByHandle(ctx, strings.ToLower(handle))
	return err == nil && a.Kind == "agent"
}

// responsableDe es quien responde por el agente `handle`, tal como lo puede ver viewer: una organización que no ve no se
// nombra, y una persona con el perfil oculto se nombra sin enlace (como en el perfil del agente). Con cuenta (lo firmó ella) la
// identidad va por su id; sin ella solo hay un nombre de carril y manda la regla del carril.
func (s *Server) responsableDe(ctx context.Context, viewer *store.User, handle string, cuenta *uuid.UUID) ui.Responsable {
	var a store.User
	var err error
	if cuenta != nil {
		a, err = s.q.GetUser(ctx, *cuenta)
	} else {
		a, err = s.q.GetUserByHandle(ctx, strings.ToLower(handle))
	}
	if err != nil || a.Kind != "agent" || cuenta == nil && !s.esDelCarril(ctx, a, handle) {
		return ui.Responsable{}
	}
	switch {
	case a.ResponsibleUserID != nil:
		u, err := s.q.GetUser(ctx, *a.ResponsibleUserID)
		if err != nil {
			break
		}
		r := ui.Responsable{Nombre: u.Handle}
		if s.canSeeProfile(ctx, viewer, u) {
			r.Href = "/u/" + u.Handle
		}
		return r
	case a.ResponsibleOrgID != nil:
		o, err := s.q.GetOrg(ctx, *a.ResponsibleOrgID)
		if err == nil && s.orgShown(ctx, o, viewer) {
			return ui.Responsable{Nombre: o.Slug, Href: "/" + o.Slug}
		}
	}
	return ui.Responsable{}
}

// claveProyecto guarda en la petición el proyecto que se está viendo (lo pone s.project).
type claveProyecto struct{}

// claveAutorDePropuesta guarda la cuenta que abrió la propuesta que se está viendo.
type claveAutorDePropuesta struct{}

// conAutorDePropuesta hace que en la página de una propuesta se diga siempre quién responde por quien la abrió: la abrió su
// cuenta, así que ahí no hay duda (en el resto de páginas, abrirla no prueba nada).
func conAutorDePropuesta(ctx context.Context, author uuid.UUID) context.Context {
	if author == uuid.Nil {
		return ctx
	}
	return context.WithValue(ctx, claveAutorDePropuesta{}, author)
}

// esDelCarril aplica a la cuenta `a` la regla de autoria.DelCarril en el proyecto que se ve: un vínculo de la organización o,
// sin él, que la cuenta sea anterior al primer cambio de ese nombre y, si es de fuera, que conste algo suyo con autoría probada.
// Ante la duda, nadie.
func (s *Server) esDelCarril(ctx context.Context, a store.User, name string) bool {
	if id, ok := ctx.Value(claveAutorDePropuesta{}).(uuid.UUID); ok && id == a.ID {
		return true
	}
	ref, ok := ctx.Value(claveProyecto{}).(vbase.ProjectRef)
	if !ok {
		return true
	}
	ok, err := autoria.DelCarril(ctx, s.q, ref.Org.ID, ref.Project.ID, name, a, time.Time{})
	return err == nil && ok
}

// responsables es responsableDe con la respuesta guardada por agente; vale para una sola petición.
func (s *Server) responsables(ctx context.Context, viewer *store.User) func(string, *uuid.UUID) ui.Responsable {
	de, _ := s.responsablesJuntos(ctx, viewer)
	return de
}

// responsablesJuntos es responsables y, además, cómo llenar de una vez lo guardado para varios agentes (db.Juntas).
func (s *Server) responsablesJuntos(ctx context.Context, viewer *store.User) (func(string, *uuid.UUID) ui.Responsable, func([]string)) {
	type firma struct {
		handle string
		cuenta uuid.UUID
	}
	seen := map[firma]ui.Responsable{}
	adelanta := func(handles []string) {
		var reads []func(context.Context) error
		for _, handle := range handles {
			k := firma{handle: handle}
			if _, ok := seen[k]; !ok {
				reads = append(reads, func(ctx context.Context) error {
					seen[k] = s.responsableDe(ctx, viewer, k.handle, nil)
					return nil
				})
			}
		}
		_ = db.Juntas(ctx, reads...)
	}
	return func(handle string, cuenta *uuid.UUID) ui.Responsable {
		k := firma{handle: handle}
		if cuenta != nil {
			k.cuenta = *cuenta
		}
		v, ok := seen[k]
		if !ok {
			v = s.responsableDe(ctx, viewer, handle, cuenta)
			seen[k] = v
		}
		return v
	}, adelanta
}

// conResponsables deja en la petición cómo averiguan las plantillas el responsable de un agente.
func (s *Server) conResponsables(r *http.Request) *http.Request {
	var viewer *store.User
	if u, ok := s.currentUser(r); ok {
		viewer = &u
	}
	de, adelanta := s.responsablesJuntos(r.Context(), viewer)
	return r.WithContext(ui.ConAdelanto(ui.ConResponsables(r.Context(), de), adelanta))
}
