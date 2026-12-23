package web

// Guía de contribución de un proyecto: lo que el proyecto dice de sí mismo (CONTRIBUTING.md y la plantilla de propuesta, que se
// leen del tronco) y la página «Cómo contribuir», que explica de punta a punta cómo proponer un cambio según quién mira.

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/labels"
	"jighub/internal/onboarding"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// firstChangeLabel es la etiqueta del juego por defecto que marca lo bueno para empezar.
const firstChangeLabel = labels.FirstChange

// GuideVM es la guía de contribución del proyecto lista para mostrarse.
type GuideVM struct {
	Path     string // ruta en el tronco, con sus mayúsculas
	Href     string // la página de comunidad que la muestra entera
	HTML     string // markdown ya convertido a HTML seguro
	FileHref string // el archivo en el código
	From     string // org/perfil si la guía se hereda del proyecto `perfil` de la organización; vacío si es propia
	FromHref string

	src *ProjectRef // el proyecto que tiene el archivo, si no es este
}

// ContribInfo es lo que el proyecto publicó sobre cómo contribuir, leído de la punta del tronco.
type ContribInfo struct {
	Guide    *GuideVM
	Conduct  string // enlace al código de conducta, si hay
	Security string // enlace a la política de seguridad, si hay
	Support  string // enlace a «dónde pedir ayuda» (SUPPORT.md), si hay
}

// contribInfo lee del tronco la guía y los archivos de comunidad que acompañan. Lo que no existe o no se puede
// leer simplemente no sale: ninguna pantalla depende de que el proyecto los tenga.
func (s *Server) contribInfo(ctx context.Context, ref ProjectRef, tip uint64, u *store.User) ContribInfo {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "contrib:" + jigKey(p) + ":" + strconv.FormatUint(tip, 10) + ":" + strconv.FormatInt(ix.TouchTip, 10)
	info, _ := memo(s.cache, key, time.Minute, func() (ContribInfo, error) {
		var out ContribInfo
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return out, nil
		}
		for _, f := range community.FindCommunityFiles(root) {
			if !f.Present {
				continue
			}
			switch f.Key {
			case "guia":
				out.Guide = &GuideVM{Path: f.Path, Href: ref.Base() + "/comunidad/guia", FileHref: ref.Base() + "/archivo/" + f.Path}
			case "conducta":
				out.Conduct = ref.Base() + "/comunidad/conducta"
			case "seguridad":
				out.Security = ref.Base() + "/comunidad/seguridad"
			case "soporte":
				out.Support = ref.Base() + "/comunidad/soporte"
			}
		}
		return out, nil
	})
	// Lo que falta aquí se toma del proyecto `perfil` de la organización, si quien mira lo puede ver (comunidad_estandares.go).
	if info.Guide == nil || info.Conduct == "" || info.Security == "" || info.Support == "" {
		for _, f := range cfileVMs(ref, s.communitySetOf(ctx, ref, u)) {
			if !f.Present || !f.Inherited {
				continue
			}
			switch f.Key {
			case "guia":
				if info.Guide == nil {
					info.Guide = &GuideVM{Path: f.Path, Href: f.Href, FileHref: f.Raw, From: f.From, FromHref: f.FromHref, src: f.Src}
				}
			case "conducta":
				info.Conduct = f.Href
			case "seguridad":
				info.Security = f.Href
			case "soporte":
				info.Support = f.Href
			}
		}
	}
	if info.Guide != nil {
		g := *info.Guide // la copia cacheada se comparte: no se toca
		src, gtip := ref, tip
		if g.src != nil {
			src = *g.src
			st, err := s.loadStatus(ctx, src.Project)
			gtip = st.Tip
			if err != nil {
				gtip = 0
			}
		}
		g.HTML = ""
		if gtip > 0 {
			g.HTML = s.readme(ctx, src.Project, gtip, g.Path, dirOf(g.Path), codeLinks{Base: src.Base(), Tx: gtip, AtTip: true})
		}
		info.Guide = &g
		if g.HTML == "" {
			info.Guide = nil
		}
	}
	return info
}

func dirOf(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[:i]
	}
	return ""
}

// ---------- página «Cómo contribuir» ----------

// ContribItem es una línea de las listas de «Primeras contribuciones».
type ContribItem struct {
	Title    string
	Href     string
	Ref      string // #7
	Who      string
	WhoAgent bool
	At       time.Time
	Comments int
}

// ContribVM es la página «Cómo contribuir» de un proyecto.
type ContribVM struct {
	Page
	Base       string
	Role       string // anonimo | cuenta | miembro | agente | sinpermiso
	CanPropose bool
	Info       ContribInfo
	Templates  []community.ProposalTemplate // las plantillas de propuesta del proyecto
	// PathsPending: el índice de rutas no llega a la punta, así que no encontrar una guía no dice que no la haya.
	PathsPending bool
	API          string // dirección de la API de propuestas de este proyecto
	Curl         string
	TokenHref    string // crea un token de propuesta con los permisos ya marcados
	Quotas       community.Quotas
	MyQuota      bool // Quotas es el cupo de quien mira
	Level        string
	Rep          community.Rep
	Starters     []ContribItem
	StartersAll  string
	StartersN    int
	StartersTag  string // la etiqueta de la lista: la de agentes si quien mira es un agente
	AgentReadyN  int    // abiertas «apto para agentes», cuando la lista es la de personas
	AgentReady   string // dónde verlas
	Open         []ContribItem
	OpenN        int
	OriginName   string
	OriginHref   string
	// OtherMachine son `jig login` y `jig clone` en la instalación propia con jigd expuesto; en la nube los da «Primeros pasos».
	OtherMachine []onboarding.Step
	// AsksHelp: el proyecto marcó que busca ayuda (ofrecimientos.go). ManagesHelp: quien mira puede marcarlo.
	AsksHelp    bool
	ManagesHelp bool
}

func (s *Server) contribute(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "propuestas", "Cómo contribuir", Crumb{Label: "Propuestas", Href: ref.Base() + "/propuestas"}, Crumb{Label: "Cómo contribuir"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := ContribVM{Page: pg, Base: ref.Base(), Quotas: community.QuotasFor(community.LevelNew)}
	vm.CanPropose = s.can(ctx, u, authz.ProjectPropose, ref)
	switch {
	case u == nil:
		vm.Role = "anonimo"
	case u.Kind == "agent":
		vm.Role = "agente"
	case s.can(ctx, u, authz.ProjectLand, ref):
		vm.Role = "miembro"
	case vm.CanPropose:
		vm.Role = "cuenta"
	default:
		vm.Role = "sinpermiso"
	}
	if u != nil {
		if q, rep, err := s.com.QuotasOf(ctx, *u); err == nil {
			vm.Quotas, vm.Rep, vm.MyQuota, vm.Level = q, rep, true, community.LevelLabel(rep.Level)
		}
	}
	vm.PathsPending = !s.ensurePaths(ctx, ref.Project, pg.Status.Tip)
	if !ref.Project.ArchivedAt.Valid {
		on, err := s.com.AsksForHelp(ctx, ref.Project)
		vm.AsksHelp = err == nil && on
		vm.ManagesHelp = err == nil && !on && u != nil && s.can(ctx, u, authz.ProjectSettings, ref)
	}
	vm.Info = s.contribInfo(ctx, ref, pg.Status.Tip, u)
	vm.Templates = s.proposalTemplates(ctx, ref, u, pg.Status.Tip)
	slug := ref.Org.Slug + "/" + ref.Project.Slug
	vm.API = strings.TrimRight(s.cfg.BaseURL, "/") + "/api/v1/projects/" + slug + "/proposals"
	vm.Curl = contribCurl(vm.API, pg.Status.Tip)
	if remote := s.cfg.JigdRemoteURL(); s.jigFolders() && remote != "" {
		// Sin el paso del instalador: /install.sh no lo sirve toda instalación propia.
		vm.OtherMachine = onboarding.RemoteSteps(s.cfg.BaseURL, remote, ref.Base(), ref.Project.JigdProject)[2:4]
	}
	vm.TokenHref = "/ajustes/tokens?" + url.Values{"nombre": {"Propuestas a " + slug}, "permiso": {string(authz.ProjectRead), string(authz.ProjectPropose)}, "proyecto": {slug}}.Encode()
	if op, org := s.visibleOrigin(ctx, ref.Project, u); op != nil {
		vm.OriginName = org.Slug + "/" + op.Slug
		vm.OriginHref = ProjectRef{Org: *org, Project: *op}.Base() + "/propuestas/nueva?derivado=" + slug
	}

	cp := convProject(ref)
	vm.StartersTag = firstChangeLabel
	if vm.Role == "agente" {
		vm.StartersTag = labels.AgentReady
	} else {
		agentQ := issues.Query{State: "open", Labels: []string{labels.AgentReady}}
		if res, err := s.issues.List(ctx, cp, agentQ); err == nil {
			vm.AgentReadyN, vm.AgentReady = res.Total, ref.Base()+"/issues?q="+url.QueryEscape(agentQ.String())
		}
	}
	q := issues.Query{State: "open", Labels: []string{vm.StartersTag}}
	vm.StartersAll = ref.Base() + "/issues?q=" + url.QueryEscape(q.String())
	if res, err := s.issues.List(ctx, cp, q); err == nil {
		vm.StartersN = res.Total
		for i, it := range res.Items {
			if i >= 6 {
				break
			}
			vm.Starters = append(vm.Starters, ContribItem{Title: it.Title, Href: issueBase(ref, it.Number), Ref: "#" + strconv.Itoa(it.Number), Who: it.Author.Name, WhoAgent: it.Author.Kind == "agent", At: it.UpdatedAt, Comments: it.Comments})
		}
	}
	if items, err := s.props.List(ctx, ref.Project, proposals.ListFilter{State: proposals.StateOpen, Limit: 30}); err == nil {
		for _, it := range items {
			if u != nil && it.Author.ID == u.ID {
				continue
			}
			vm.OpenN++
			if len(vm.Open) < 5 {
				vm.Open = append(vm.Open, ContribItem{Title: it.Title, Href: ref.Base() + "/propuestas/" + strconv.Itoa(it.Number), Ref: "#" + strconv.Itoa(it.Number), Who: it.Author.Handle, WhoAgent: it.Author.Kind == "agent", At: it.UpdatedAt})
			}
		}
	}
	s.touch(ref)
	s.render(w, r, http.StatusOK, contribPage(vm))
}

// contribCurl es un ejemplo real de crear una propuesta con la API. El token va en una variable de entorno, nunca escrito.
func contribCurl(api string, tip uint64) string {
	return "curl -sS -X POST '" + api + "' \\\n" +
		"  -H \"Authorization: Bearer $JIGHUB_TOKEN\" \\\n" +
		"  -H 'Content-Type: application/json' \\\n" +
		"  -d '{\n" +
		"    \"title\": \"Corrige el enlace roto del README\",\n" +
		"    \"body\": \"El enlace a la guía daba 404. Cierra #12.\",\n" +
		"    \"base_tx\": " + strconv.FormatUint(tip, 10) + ",\n" +
		"    \"files\": [{\"path\": \"README.md\", \"content\": \"# Proyecto\\n\\nVer la [guía](docs/guia.md).\\n\"}]\n" +
		"  }'"
}

// propFormGuide añade al formulario de una propuesta nueva la guía del proyecto y sus plantillas.
func (s *Server) propFormGuide(ctx context.Context, ref ProjectRef, u *store.User, vm *PropFormVM) {
	info := s.contribInfo(ctx, ref, vm.Tip, u)
	vm.Guide, vm.Conduct = info.Guide, info.Conduct
	vm.Welcome = s.welcomeFor(ctx, ref, u, "", "", false)
	vm.ContribHref = ref.Base() + "/contribuir"
	vm.Templates = s.proposalTemplates(ctx, ref, u, vm.Tip)
}
