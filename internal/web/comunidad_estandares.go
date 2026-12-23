package web

import (
	"context"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/nombres"
	"jighub/internal/store"
)

// Archivos de comunidad por defecto de la organización y estándares de comunidad de un proyecto (docs/COMUNIDAD-WEB.md).
//
// La fuente de cada archivo se decide en un solo lugar, communitySetOf: el archivo propio del proyecto manda; si falta y es heredable
// (guía, conducta, seguridad, soporte), vale el del proyecto `perfil` de la organización, siempre que quien mira pueda verlo. No se copia
// nada: la pantalla dice de qué proyecto viene. La portada, la página Comunidad, las páginas de cada archivo, «Cómo contribuir» y la
// lista de estándares usan este resultado.

// rootInfo es lo que el índice de rutas dice de la raíz de un proyecto: las rutas y los archivos de comunidad que contiene.
type rootInfo struct {
	Root  map[string]string
	Files []community.FoundFile
}

func (s *Server) rootInfoOf(ctx context.Context, p store.Project) (rootInfo, error) {
	// Lo calculado con el índice de rutas a medias no sobrevive a que avance.
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	// Por jigKey, como lo demás que sale de lo leído de jig: cambia al desligar.
	return memo(s.cache, "croot:"+jigKey(p)+":"+strconv.FormatInt(ix.TouchTip, 10), time.Minute, func() (rootInfo, error) {
		root, err := s.com.RootFiles(ctx, p.ID)
		return rootInfo{Root: root, Files: community.FindCommunityFiles(root)}, err
	})
}

// communitySet es el resultado de decidir la fuente de los archivos de comunidad de un proyecto para quien mira.
type communitySet struct {
	Files   []community.ResolvedFile
	Root    map[string]string // la raíz del propio proyecto
	Profile *ProjectRef       // el proyecto `perfil` de la organización, si existe y quien mira lo puede ver; nil si no
	// ProfileRoot es la raíz de ese proyecto.
	ProfileRoot map[string]string
}

// profileSource es el proyecto `perfil` de la organización de ref, si ref no es él y quien mira lo puede ver.
func (s *Server) profileSource(ctx context.Context, ref ProjectRef, u *store.User) (ProjectRef, bool) {
	if nombres.SameProject(ref.Project.Slug, perfilProject) {
		return ProjectRef{}, false
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: perfilProject})
	if err != nil || p.ID == ref.Project.ID || !s.canView(ctx, p, u) {
		return ProjectRef{}, false
	}
	return ProjectRef{Org: ref.Org, Project: p}, true
}

// communitySetOf decide de dónde sale cada archivo de comunidad de ref para quien mira (u nil: una visita sin cuenta).
func (s *Server) communitySetOf(ctx context.Context, ref ProjectRef, u *store.User) communitySet {
	own, _ := s.rootInfoOf(ctx, ref.Project)
	set := communitySet{Root: own.Root}
	var profile []community.FoundFile
	if pr, ok := s.profileSource(ctx, ref, u); ok {
		set.Profile = &pr
		if info, err := s.rootInfoOf(ctx, pr.Project); err == nil {
			profile, set.ProfileRoot = info.Files, info.Root
		}
	}
	set.Files = community.ResolveFiles(own.Files, profile)
	return set
}

// cfileVMs arma los archivos de comunidad para mostrarlos: propios, o heredados con el proyecto de origen.
func cfileVMs(ref ProjectRef, set communitySet) []CFileVM {
	var out []CFileVM
	for _, f := range set.Files {
		cf := CFileVM{Key: f.Key, Label: f.Label, Help: f.Help, Present: f.Present, Path: f.Path}
		if f.Present {
			src := ref
			if f.Inherited && set.Profile != nil {
				src = *set.Profile
				cf.Inherited, cf.From, cf.FromHref, cf.Src = true, src.Org.Slug+"/"+src.Project.Slug, src.Base(), set.Profile
			}
			cf.Raw = src.Base() + "/archivo/" + f.Path
			cf.Href = ref.Base() + "/comunidad/" + f.Key
			if f.Key == "licencia" || f.Key == "readme" {
				cf.Href = cf.Raw
			}
		}
		out = append(out, cf)
	}
	return out
}

// StandardVM es un ítem de «Estándares de comunidad» ya listo para pintar.
type StandardVM struct {
	Label     string
	Help      string
	Done      bool
	Detail    string // lo encontrado: una ruta, la licencia…
	SeeHref   string // dónde verlo, si está hecho
	Inherited bool
	From      string // org/perfil, si es heredado
	FromHref  string
	FixLabel  string // cómo añadirlo, si falta
	FixHref   string
	// CreateHref abre el editor de la web con la ruta ya puesta; solo para quien mantiene y puede editar.
	CreateHref string
}

// standardsHelp es la ayuda que explica cómo añadir cada ítem.
const standardsHelp = "/ayuda/comunidad"

// standardVMs evalúa los estándares del proyecto y los deja listos para la página. maintainer decide si el arreglo de un ajuste
// apunta a Ajustes → Presentación (quien puede cambiarlo) o a la ayuda.
func (s *Server) standardVMs(ctx context.Context, ref ProjectRef, set communitySet, files []CFileVM, maintainer bool) []StandardVM {
	p := ref.Project
	in := community.StandardInput{Description: p.Description, Files: set.Files, Root: set.Root, Topics: p.Topics, DiscussionsOn: p.DiscussionsOn}
	if set.Profile != nil {
		in.ProfileName = set.Profile.Org.Slug + "/" + set.Profile.Project.Slug
		in.ProfileRoot = set.ProfileRoot
	}
	if f, err := s.q.GetProjectFacets(ctx, p.ID); err == nil {
		in.License = f.License
	}
	byKey := map[string]CFileVM{}
	for _, f := range files {
		byKey[f.Key] = f
	}
	var out []StandardVM
	for _, st := range community.StandardsOf(in) {
		vm := StandardVM{Label: st.Label, Help: st.Help, Done: st.Done, Detail: st.Detail, Inherited: st.Inherited}
		if f, ok := byKey[st.File]; ok && st.Done {
			vm.SeeHref = f.Href
			if st.Inherited {
				vm.From, vm.FromHref = f.From, f.FromHref
			}
		}
		if st.Done && st.Key == "plantilla-propuesta" && st.Detail != "" {
			vm.SeeHref = ref.Base() + "/archivo/" + st.Detail
			if st.Inherited && set.Profile != nil {
				vm.SeeHref = set.Profile.Base() + "/archivo/" + st.InheritedPath
				vm.From, vm.FromHref = set.Profile.Org.Slug+"/"+set.Profile.Project.Slug, set.Profile.Base()
			}
		}
		if !st.Done {
			switch {
			case st.Setting && maintainer:
				vm.FixLabel, vm.FixHref = "Abrir Presentación", ref.Base()+"/ajustes/presentacion"
				if st.Key == "discusiones" {
					vm.FixLabel, vm.FixHref = "Abrir Secciones", ref.Base()+"/ajustes/secciones"
				}
			default:
				vm.FixLabel, vm.FixHref = "Cómo añadirlo", standardsHelp
				if path := community.StandardPath(st.Key); path != "" && maintainer && !p.ArchivedAt.Valid && !codeClosed(ctx) {
					vm.CreateHref = createCommunityHref(ref, path, st.Key)
				}
			}
		}
		out = append(out, vm)
	}
	return out
}

// createCommunityHref abre el editor con la ruta puesta y, si la hay, con el texto de partida.
func createCommunityHref(ref ProjectRef, path, key string) string {
	href := ref.Base() + "/crear/?archivo=" + url.QueryEscape(path)
	// El Léame abre el editor vacío: ahí se eligen las plantillas de README.
	if _, ok := community.StarterText(key, ""); ok && key != "readme" {
		href += "&plantilla=comunidad-" + key
	}
	return href
}

// standardsSummary es «N de M»: solo la ve quien mantiene el proyecto.
func standardsSummary(list []StandardVM) (done, total int) {
	for _, s := range list {
		if s.Done {
			done++
		}
	}
	return done, len(list)
}

// missingProfileNote completa el aviso de un archivo que falta: si la organización tiene un proyecto `perfil`, tampoco tiene el archivo.
func missingProfileNote(vm CommunityFileVM) string {
	if !community.Inheritable(vm.File.Key) {
		return ""
	}
	if vm.HasProfile {
		return " Tampoco lo tiene " + vm.ProfileName + ", el proyecto perfil de la organización, que lo daría a todos sus proyectos."
	}
	return " Si lo añades al proyecto perfil de la organización, lo heredan todos sus proyectos que no tengan el suyo."
}
