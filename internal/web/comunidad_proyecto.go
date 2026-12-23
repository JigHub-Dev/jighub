package web

import (
	"net/http"
	"path"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// CommunityVM es la página «Comunidad» de un proyecto: salud (archivos de comunidad), estrellas, observadores y derivados.
type CommunityVM struct {
	Page
	Ref         ProjectRef
	Files       []CFileVM
	Missing     int
	Stars       int
	Stargazers  []PersonRef
	Watchers    int
	Watching    []PersonRef
	Forks       int
	CanModerate bool
	OpenReports int // reportes y apelaciones abiertos
	Social      *SocialVM
	Sanctioned  bool          // quien mira tiene sanciones en el proyecto: se le ofrece su nota y apelar
	AgentFilter AgentFilterVM // chip «Ocultar agentes» sobre estrellas y observadores (agentes_filtro.go)

	// Estándares de comunidad (comunidad_estandares.go). El resumen «N de M» lo ve solo quien mantiene el proyecto.
	Standards   []StandardVM
	StdDone     int
	StdTotal    int
	ShowSummary bool
	ProfileHref string // el proyecto `perfil` de la organización, si quien mira lo puede ver y no es este
	ProfileName string
	// PathsPending: el índice de rutas (del proyecto o del `perfil` que hereda) no llega a la punta: lo que falta no se sabe aún.
	PathsPending bool
	// El saludo a quien llega (saludo.go): solo se enseña a quien mantiene, con dónde verlo y cómo cambiarlo.
	WelcomeHref   string // el archivo, si existe
	WelcomeFrom   string // org/perfil si se hereda
	WelcomeChange string // editarlo o crearlo en la web; vacío si no se puede
}

func (s *Server) communityPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := CommunityVM{Ref: ref, AgentFilter: agentFilterOf(r)}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Comunidad", Crumb{Label: "Comunidad"})
	vm.PathsPending = !s.pathsReady(ctx, ref.Project) // antes de leer la raíz: así se lee lo más al día posible
	vm.Social = s.socialFor(ctx, ref, u, 0)
	vm.Files = vm.Social.Files
	if pr := vm.Social.set.Profile; pr != nil && !s.pathsReady(ctx, pr.Project) {
		vm.PathsPending = true
	}
	for _, f := range vm.Files {
		if !f.Present {
			vm.Missing++
		}
	}
	vm.Stars, vm.Watchers, vm.Forks = vm.Social.Stars, vm.Social.Watchers, vm.Social.Forks
	if rows, err := s.q.ListStargazers(ctx, store.ListStargazersParams{ProjectID: ref.Project.ID, Limit: 40}); err == nil {
		for _, g := range rows {
			if s.listed(ctx, g.Kind, g.ProfileHidden, g.AgentPublic, g.ResponsibleOrgID) {
				vm.Stargazers = append(vm.Stargazers, personRef(g.Handle, g.DisplayName, g.Kind))
			}
		}
	}
	if rows, err := s.q.ListWatchers(ctx, store.ListWatchersParams{ProjectID: ref.Project.ID, Limit: 40}); err == nil {
		for _, g := range rows {
			if s.listed(ctx, g.Kind, g.ProfileHidden, g.AgentPublic, g.ResponsibleOrgID) {
				ref := personRef(g.Handle, g.DisplayName, g.Kind)
				ref.Note = map[string]string{"todo": "observa todo", "excepciones": "solo lo importante"}[g.Level]
				vm.Watching = append(vm.Watching, ref)
			}
		}
	}
	if vm.AgentFilter.On {
		vm.Stargazers, vm.Watching = dropAgents(vm.Stargazers), dropAgents(vm.Watching)
	}
	if u != nil && s.can(ctx, u, authz.ProjectSettings, ref) {
		vm.CanModerate = true
		if n, err := s.q.CountOpenModerationOfProject(ctx, &ref.Project.ID); err == nil {
			vm.OpenReports = int(n)
		}
	}
	if vm.CanModerate {
		s.welcomeSettings(ctx, ref, u, &vm)
	}
	vm.Standards = s.standardVMs(ctx, ref, vm.Social.set, vm.Files, vm.CanModerate)
	vm.StdDone, vm.StdTotal = standardsSummary(vm.Standards)
	vm.ShowSummary = vm.CanModerate
	if pr := vm.Social.set.Profile; pr != nil {
		vm.ProfileHref, vm.ProfileName = pr.Base(), pr.Org.Slug+"/"+pr.Project.Slug
	}
	if u != nil {
		if rows, err := s.com.SanctionsOf(ctx, ref.Project.ID, *u); err == nil {
			for _, r := range rows {
				vm.Sanctioned = vm.Sanctioned || !r.Lifted
			}
		}
	}
	s.render(w, r, http.StatusOK, communityPageView(vm))
}

// CommunityFileVM es un archivo de comunidad mostrado dentro de jighub.
type CommunityFileVM struct {
	Page
	Ref   ProjectRef
	File  CFileVM
	Path  string
	HTML  string
	Tx    uint64
	Files []CFileVM

	// Heredado del proyecto `perfil` de la organización: se dice de dónde viene.
	Inherited bool
	From      string
	FromHref  string
	// HasProfile: la organización tiene un `perfil` visible (para decir que tampoco lo tiene).
	HasProfile   bool
	ProfileName  string
	PathsPending bool // el índice de rutas no llega a la punta: que no aparezca el archivo no dice que no esté
}

func (s *Server) communityFile(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	key := r.PathValue("file")
	pending := !s.pathsReady(ctx, ref.Project)
	soc := s.socialFor(ctx, ref, u, 0)
	if pr := soc.set.Profile; pr != nil && !s.pathsReady(ctx, pr.Project) {
		pending = true
	}
	var file *CFileVM
	for i := range soc.Files {
		if soc.Files[i].Key == key && key != "licencia" && key != "readme" {
			file = &soc.Files[i]
		}
	}
	if file == nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "comunidad", file.Label, Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: file.Label})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := CommunityFileVM{Page: pg, Ref: ref, File: *file, Tx: pg.Status.Tip, Files: soc.Files, PathsPending: pending}
	if pr := soc.set.Profile; pr != nil {
		vm.HasProfile, vm.ProfileName = true, pr.Org.Slug+"/"+pr.Project.Slug
	}
	if !file.Present {
		s.render(w, r, http.StatusOK, communityFileView(vm))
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
	l := codeLinks{Base: src.Base(), Tx: tip, AtTip: true}
	vm.HTML = s.readme(ctx, src.Project, tip, rawPath, path.Dir(rawPath), l)
	s.render(w, r, http.StatusOK, communityFileView(vm))
}
