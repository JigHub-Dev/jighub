package web

import (
	"context"
	"log/slog"
	"net/http"
	"path"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

func (s *Server) communityPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := vcomunidad.CommunityVM{Ref: ref, AgentFilter: agentFilterOf(r)}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.ComunidadGenteComunidad.T(ctx), vbase.Crumb{Label: textos.ComunidadGenteComunidad.T(ctx)})
	vm.PathsPending = !s.pathsReady(ctx, ref.Project) // antes de leer la raíz: así se lee lo más al día posible
	vm.Social = s.socialFor(ctx, ref, u, 0)
	vm.Files = vm.Social.Files
	vm.FilesUnread = vm.Social.Set.Unread
	if pr := vm.Social.Set.Profile; pr != nil && !s.pathsReady(ctx, pr.Project) {
		vm.PathsPending = true
	}
	for _, f := range vm.Files {
		if !f.Present {
			vm.Missing++
		}
	}
	vm.Stars, vm.Watchers, vm.Forks = vm.Social.Stars, vm.Social.Watchers, vm.Social.Forks
	// Las dos listas van juntas, y lo que se pregunta por cada cuenta también (db.Juntas).
	_ = db.Juntas(ctx,
		func(ctx context.Context) error {
			rows, err := s.q.ListStargazers(ctx, store.ListStargazersParams{ProjectID: ref.Project.ID, Limit: 40})
			if err != nil {
				slog.ErrorContext(ctx, "comunidad: no se pudieron leer las estrellas", "proyecto", ref.Project.ID, "error", err)
				vm.StarsUnread = true
				return nil
			}
			shown := s.listedAmong(ctx, len(rows), func(ctx context.Context, i int) bool {
				g := rows[i]
				return s.listed(ctx, g.Kind, g.ProfileHidden, g.AgentPublic, g.ResponsibleOrgID)
			})
			for i, g := range rows {
				if shown[i] {
					vm.Stargazers = append(vm.Stargazers, personRef(g.Handle, g.DisplayName, g.Kind))
				}
			}
			return nil
		},
		func(ctx context.Context) error {
			rows, err := s.q.ListWatchers(ctx, store.ListWatchersParams{ProjectID: ref.Project.ID, Limit: 40})
			if err != nil {
				slog.ErrorContext(ctx, "comunidad: no se pudo leer quién observa", "proyecto", ref.Project.ID, "error", err)
				vm.WatchingUnread = true
				return nil
			}
			shown := s.listedAmong(ctx, len(rows), func(ctx context.Context, i int) bool {
				g := rows[i]
				return s.listed(ctx, g.Kind, g.ProfileHidden, g.AgentPublic, g.ResponsibleOrgID)
			})
			for i, g := range rows {
				if shown[i] {
					person := personRef(g.Handle, g.DisplayName, g.Kind)
					person.Note = map[string]string{"todo": textos.ComunidadGenteObservaTodoNota.T(ctx), "excepciones": textos.ComunidadGenteObservaImportanteNota.T(ctx)}[g.Level]
					vm.Watching = append(vm.Watching, person)
				}
			}
			return nil
		})
	if vm.AgentFilter.On {
		vm.Stargazers, vm.Watching = dropAgents(vm.Stargazers), dropAgents(vm.Watching)
	}
	if u != nil && s.can(ctx, u, authz.ProjectSettings, ref) {
		vm.CanModerate = true
		n, err := s.q.CountOpenModerationOfProject(ctx, &ref.Project.ID)
		if err != nil {
			slog.ErrorContext(ctx, "comunidad: no se pudieron contar los reportes", "proyecto", ref.Project.ID, "error", err)
			vm.ReportsUnread = true
		}
		vm.OpenReports = int(n)
	}
	if vm.CanModerate {
		s.welcomeSettings(ctx, ref, u, &vm)
	}
	vm.Standards = s.standardVMs(ctx, ref, vm.Social.Set, vm.Files, vm.CanModerate)
	vm.StdDone, vm.StdTotal = standardsSummary(vm.Standards)
	vm.ShowSummary = vm.CanModerate
	if pr := vm.Social.Set.Profile; pr != nil {
		vm.ProfileHref, vm.ProfileName = pr.Base(), pr.Org.Slug+"/"+pr.Project.Slug
	}
	if u != nil {
		if rows, err := s.com.SanctionsOf(ctx, ref.Project.ID, *u); err == nil {
			for _, r := range rows {
				vm.Sanctioned = vm.Sanctioned || !r.Lifted
			}
		}
	}
	s.render(w, r, http.StatusOK, vcomunidad.CommunityPageView(vm))
}

// listedAmong es listed para n cuentas en las idas de una: lo que pregunte cada una se junta.
func (s *Server) listedAmong(ctx context.Context, n int, one func(context.Context, int) bool) []bool {
	out := make([]bool, n)
	reads := make([]func(context.Context) error, n)
	for i := range reads {
		reads[i] = func(ctx context.Context) error { out[i] = one(ctx, i); return nil }
	}
	_ = db.Juntas(ctx, reads...)
	return out
}

func (s *Server) communityFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	key := r.PathValue("file")
	pending := !s.pathsReady(ctx, ref.Project)
	soc := s.socialFor(ctx, ref, u, 0)
	if pr := soc.Set.Profile; pr != nil && !s.pathsReady(ctx, pr.Project) {
		pending = true
	}
	var file *vbase.CFileVM
	for i := range soc.Files {
		if soc.Files[i].Key == key && key != "licencia" && key != "readme" {
			file = &soc.Files[i]
		}
	}
	if file == nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "comunidad", file.Label, vbase.Crumb{Label: textos.ComunidadGenteComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: file.Label})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := vcomunidad.CommunityFileVM{Page: pg, Ref: ref, File: *file, Tx: pg.Status.Tip, Files: soc.Files, PathsPending: pending}
	if pr := soc.Set.Profile; pr != nil {
		vm.HasProfile, vm.ProfileName = true, pr.Org.Slug+"/"+pr.Project.Slug
	}
	if !file.Present && soc.Set.Unread {
		s.fail(w, r, http.StatusInternalServerError, textos.ErrAArchivoNoLeido.T(ctx), textos.ErrARecarga.T(ctx))
		return
	}
	if !file.Present {
		s.render(w, r, http.StatusOK, vcomunidad.CommunityFileView(vm))
		return
	}
	// El archivo se lee del proyecto que lo tiene: el propio, o el `perfil` de la organización si lo hereda.
	src, tip := ref, pg.Status.Tip
	if file.Inherited && file.Src != nil {
		src = *file.Src
		vm.Inherited, vm.From, vm.FromHref = true, file.From, file.FromHref
		st, err := s.loadStatus(ctx, src.Project)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		tip = st.Tip
		vm.Tx = tip
	}
	rawPath := file.Path
	vm.Path = rawPath
	l := vbase.CodeLinks{Base: src.Base(), Tx: tip, AtTip: true}
	vm.HTML = s.readme(ctx, src.Project, tip, rawPath, path.Dir(rawPath), l)
	s.render(w, r, http.StatusOK, vcomunidad.CommunityFileView(vm))
}
