package web

import (
	"context"
	"log/slog"
	"net/url"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/nombres"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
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
	ix, _ := s.indexState(ctx, p.ID)
	// Por jigKey, como lo demás que sale de lo leído de jig: cambia al desligar.
	return memo(s.cache, "croot:"+s.llave(ctx, p)+":"+strconv.FormatInt(ix.TouchTip, 10), time.Minute, func() (rootInfo, error) {
		root, err := s.com.RootFiles(db.Sola(ctx), p.ID) // memo tiene un candado: fuera de todo lote
		return rootInfo{Root: root, Files: community.FindCommunityFiles(root)}, err
	})
}

// profileSource es el proyecto `perfil` de la organización de ref, si ref no es él y quien mira lo puede ver.
func (s *Server) profileSource(ctx context.Context, ref vbase.ProjectRef, u *store.User) (vbase.ProjectRef, bool) {
	if nombres.SameProject(ref.Project.Slug, perfilProject) {
		return vbase.ProjectRef{}, false
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: perfilProject})
	if err != nil || p.ID == ref.Project.ID || !s.canView(ctx, p, u) {
		return vbase.ProjectRef{}, false
	}
	return vbase.ProjectRef{Org: ref.Org, Project: p}, true
}

// communitySetOf decide de dónde sale cada archivo de comunidad de ref para quien mira (u nil: una visita sin cuenta).
func (s *Server) communitySetOf(ctx context.Context, ref vbase.ProjectRef, u *store.User) vbase.CommunitySet {
	own, err := s.rootInfoOf(ctx, ref.Project)
	set := vbase.CommunitySet{Root: own.Root, Unread: err != nil}
	if err != nil {
		slog.WarnContext(ctx, "comunidad: no se pudo leer la raíz", "proyecto", ref.Project.ID, "error", err)
	}
	var profile []community.FoundFile
	if pr, ok := s.profileSource(ctx, ref, u); ok {
		set.Profile = &pr
		if info, err := s.rootInfoOf(ctx, pr.Project); err == nil {
			profile, set.ProfileRoot = info.Files, info.Root
		} else {
			slog.WarnContext(ctx, "comunidad: no se pudo leer la raíz del perfil", "proyecto", pr.Project.ID, "error", err)
			set.Unread = true
		}
	}
	set.Files = community.ResolveFiles(own.Files, profile)
	return set
}

// cfileVMs es cfileVMsIn en español, para quien solo usa los enlaces.
func cfileVMs(ref vbase.ProjectRef, set vbase.CommunitySet) []vbase.CFileVM {
	return cfileVMsIn(idioma.ConPeticion(context.Background(), idioma.ES), ref, set)
}

// communityFileText son el nombre y la ayuda de un archivo de comunidad en el idioma de quien mira.
func communityFileText(ctx context.Context, key, label, help string) (string, string) {
	switch key {
	case "readme":
		return textos.ComunidadGenteArchivoReadme.T(ctx), textos.ComunidadGenteArchivoReadmeAyuda.T(ctx)
	case "licencia":
		return textos.ComunidadGenteArchivoLicencia.T(ctx), textos.ComunidadGenteArchivoLicenciaAyuda.T(ctx)
	case "guia":
		return textos.ComunidadGenteArchivoGuia.T(ctx), textos.ComunidadGenteArchivoGuiaAyuda.T(ctx)
	case "conducta":
		return textos.ComunidadGenteCodigoConducta.T(ctx), textos.ComunidadGenteArchivoConductaAyuda.T(ctx)
	case "seguridad":
		return textos.ComunidadGenteArchivoSeguridad.T(ctx), textos.ComunidadGenteArchivoSeguridadAyuda.T(ctx)
	case "agentes":
		return textos.ComunidadGenteArchivoAgentes.T(ctx), textos.ComunidadGenteArchivoAgentesAyuda.T(ctx)
	case "soporte":
		return textos.ComunidadGenteArchivoSoporte.T(ctx), textos.ComunidadGenteArchivoSoporteAyuda.T(ctx)
	}
	return label, help
}

// standardText es lo mismo para un estándar de comunidad.
func standardText(ctx context.Context, key, label, help string) (string, string) {
	switch key {
	case "descripcion":
		return textos.ComunDescripcion.T(ctx), textos.ComunidadGenteEstandarDescripcionAyuda.T(ctx)
	case "seguridad":
		return textos.ComunidadGenteEstandarSeguridad.T(ctx), textos.ComunidadGenteEstandarSeguridadAyuda.T(ctx)
	case "plantillas-issue":
		return textos.ComunidadGenteEstandarPlantillasIssue.T(ctx), textos.ComunidadGenteEstandarPlantillasIssueAyuda.T(ctx)
	case "plantilla-propuesta":
		return textos.ComunidadGenteEstandarPlantillaPropuesta.T(ctx), textos.ComunidadGenteEstandarPlantillaPropuestaAyuda.T(ctx)
	case "temas":
		return textos.ComunidadGenteTemas.T(ctx), textos.ComunidadGenteEstandarTemasAyuda.T(ctx)
	case "discusiones":
		return textos.ComunidadGenteEstandarDiscusiones.T(ctx), textos.ComunidadGenteEstandarDiscusionesAyuda.T(ctx)
	}
	return communityFileText(ctx, key, label, help)
}

// cfileVMsIn arma los archivos de comunidad para mostrarlos: propios, o heredados con el proyecto de origen.
func cfileVMsIn(ctx context.Context, ref vbase.ProjectRef, set vbase.CommunitySet) []vbase.CFileVM {
	var out []vbase.CFileVM
	for _, f := range set.Files {
		label, help := communityFileText(ctx, f.Key, f.Label, f.Help)
		cf := vbase.CFileVM{Key: f.Key, Label: label, Help: help, Present: f.Present, Path: f.Path}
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

// standardsHelp es la ayuda que explica cómo añadir cada ítem.
const standardsHelp = "/ayuda/comunidad"

// standardVMs evalúa los estándares del proyecto y los deja listos para la página. maintainer decide si el arreglo de un ajuste
// apunta a Ajustes → Presentación (quien puede cambiarlo) o a la ayuda.
func (s *Server) standardVMs(ctx context.Context, ref vbase.ProjectRef, set vbase.CommunitySet, files []vbase.CFileVM, maintainer bool) []vcomunidad.StandardVM {
	p := ref.Project
	in := community.StandardInput{Description: p.Description, Files: set.Files, Root: set.Root, Topics: p.Topics, DiscussionsOn: p.DiscussionsOn}
	if set.Profile != nil {
		in.ProfileName = set.Profile.Org.Slug + "/" + set.Profile.Project.Slug
		in.ProfileRoot = set.ProfileRoot
	}
	if f, err := s.q.GetProjectFacets(ctx, p.ID); err == nil {
		in.License = f.License
	}
	byKey := map[string]vbase.CFileVM{}
	for _, f := range files {
		byKey[f.Key] = f
	}
	var out []vcomunidad.StandardVM
	for _, st := range community.StandardsOf(in) {
		label, help := standardText(ctx, st.Key, st.Label, st.Help)
		vm := vcomunidad.StandardVM{Label: label, Help: help, Done: st.Done, Detail: st.DetailIn(ctx), Inherited: st.Inherited}
		if st.Key == "licencia" && st.Done && in.License == community.LicenseOther {
			vm.Detail = textos.ComunidadGenteLicenciaPropia.T(ctx)
		}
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
				vm.FixLabel, vm.FixHref = textos.ComunidadGenteAbrirPresentacion.T(ctx), ref.Base()+"/ajustes/presentacion"
				if st.Key == "discusiones" {
					vm.FixLabel, vm.FixHref = textos.ComunidadGenteAbrirSecciones.T(ctx), ref.Base()+"/ajustes/secciones"
				}
			default:
				vm.FixLabel, vm.FixHref = textos.ComunidadGenteComoAnadirlo.T(ctx), standardsHelp
				if path := community.StandardPath(st.Key); path != "" && maintainer && !p.ArchivedAt.Valid && !vbase.CodeClosed(ctx) && !vbase.ReceiveOnly(ctx) {
					vm.CreateHref = createCommunityHref(ref, path, st.Key)
				}
			}
		}
		out = append(out, vm)
	}
	return out
}

// createCommunityHref abre el editor con la ruta puesta y, si la hay, con el texto de partida.
func createCommunityHref(ref vbase.ProjectRef, path, key string) string {
	href := ref.Base() + "/crear/?archivo=" + url.QueryEscape(path)
	// El Léame abre el editor vacío: ahí se eligen las plantillas de README.
	if _, ok := community.StarterText(key, ""); ok && key != "readme" {
		href += "&plantilla=comunidad-" + key
	}
	return href
}

// standardsSummary es «N de M»: solo la ve quien mantiene el proyecto.
func standardsSummary(list []vcomunidad.StandardVM) (done, total int) {
	for _, s := range list {
		if s.Done {
			done++
		}
	}
	return done, len(list)
}
