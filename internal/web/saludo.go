package web

// El saludo a quien contribuye por primera vez (community/saludo.go): se enseña en el formulario de issue y en el de
// propuesta, y a quien lo abrió, en la página de eso primero que hizo. Solo lo ve esa persona.

import (
	"context"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// Welcome es el saludo listo para pintar.
type Welcome struct {
	HTML     string // markdown ya convertido a HTML seguro
	From     string // org/perfil si se hereda; vacío si es del proyecto
	FromHref string
	Sent     bool // ya abrió algo: es un agradecimiento
}

// welcomeSource es el proyecto que tiene el saludo para quien mira (el propio o el `perfil` de la organización) y su ruta.
// Ruta vacía: no hay saludo.
func (s *Server) welcomeSource(ctx context.Context, ref ProjectRef, u *store.User) (ProjectRef, string) {
	if info, err := s.rootInfoOf(ctx, ref.Project); err == nil && info.Root[community.WelcomeFile] != "" {
		return ref, info.Root[community.WelcomeFile]
	}
	if profile, ok := s.profileSource(ctx, ref, u); ok {
		if info, err := s.rootInfoOf(ctx, profile.Project); err == nil && info.Root[community.WelcomeFile] != "" {
			return profile, info.Root[community.WelcomeFile]
		}
	}
	return ProjectRef{}, ""
}

// welcomeSettings rellena la parte del saludo en la página Comunidad de quien mantiene.
func (s *Server) welcomeSettings(ctx context.Context, ref ProjectRef, u *store.User, vm *CommunityVM) {
	src, path := s.welcomeSource(ctx, ref, u)
	if path != "" {
		vm.WelcomeHref = src.Base() + "/archivo/" + path
		if src.Project.ID != ref.Project.ID {
			vm.WelcomeFrom = src.Org.Slug + "/" + src.Project.Slug
		}
	}
	if ref.Project.ArchivedAt.Valid || codeClosed(ctx) {
		return
	}
	if path != "" && vm.WelcomeFrom == "" {
		vm.WelcomeChange = ref.Base() + "/editar/" + path
	} else {
		vm.WelcomeChange = createCommunityHref(ref, community.WelcomeFile, community.WelcomeKey)
	}
}

// welcomeFor es el saludo para u, o nil si no hay, no se puede leer o u no es nuevo aquí. kind y key son la página de lo
// que abrió (sent) y van vacíos en un formulario.
func (s *Server) welcomeFor(ctx context.Context, ref ProjectRef, u *store.User, kind, key string, sent bool) *Welcome {
	if u == nil {
		return nil
	}
	src, path := s.welcomeSource(ctx, ref, u)
	if path == "" {
		return nil
	}
	viewer, ok := ctxActor(ctx)
	if !ok {
		viewer = actorOf(u)
	}
	newcomer, err := s.com.Newcomer(ctx, viewer, ref.Project, kind, key)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo saber si es su primera contribución", "error", err)
		return nil
	}
	if !newcomer {
		return nil
	}
	st, err := s.loadStatus(ctx, src.Project)
	if err != nil || st.Tip == 0 {
		return nil
	}
	out := &Welcome{HTML: s.readme(ctx, src.Project, st.Tip, path, dirOf(path), codeLinks{Base: src.Base(), Tx: st.Tip, AtTip: true}), Sent: sent}
	if out.HTML == "" {
		return nil
	}
	if src.Project.ID != ref.Project.ID {
		out.From, out.FromHref = src.Org.Slug+"/"+src.Project.Slug, src.Base()
	}
	return out
}

// greet deja en la bandeja de quien acaba de abrir lo primero suyo el aviso del saludo (conv/saludo.go). Sin archivo de saludo
// que esa cuenta pueda leer no hace nada.
func (s *Server) greet(ctx context.Context, org store.Organization, p store.Project, userID uuid.UUID, kind, key string) {
	u, err := s.q.GetUser(ctx, userID)
	if err != nil {
		return
	}
	ref := ProjectRef{Org: org, Project: p}
	if _, path := s.welcomeSource(ctx, ref, &u); path == "" {
		return
	}
	if err := s.conv.Welcome(ctx, conv.Subject{Project: convProject(ref), Kind: kind, Key: key}, u.ID); err != nil {
		slog.WarnContext(ctx, "no se pudo dejar el saludo del proyecto", "proyecto", p.Slug, "error", err)
	}
}
