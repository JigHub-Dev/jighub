package web

// Guía de contribución de un proyecto: lo que el proyecto dice de sí mismo (CONTRIBUTING.md y la plantilla de propuesta, que se
// leen del tronco) y la página «Cómo contribuir», que explica de punta a punta cómo proponer un cambio según quién mira.

import (
	"context"
	"log/slog"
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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcomunidad"
)

// firstChangeLabel es la etiqueta del juego por defecto que marca lo bueno para empezar.
const firstChangeLabel = labels.FirstChange

// contribInfo lee del tronco la guía y los archivos de comunidad que acompañan. Lo que no existe o no se puede
// leer simplemente no sale: ninguna pantalla depende de que el proyecto los tenga.
func (s *Server) contribInfo(ctx context.Context, ref vbase.ProjectRef, tip uint64, u *store.User) vcomunidad.ContribInfo {
	p := ref.Project
	ix, _ := s.q.GetIndexState(ctx, p.ID)
	key := "contrib:" + s.llave(ctx, p) + ":" + strconv.FormatUint(tip, 10) + ":" + strconv.FormatInt(ix.TouchTip, 10)
	info, err := memo(s.cache, key, time.Minute, func() (vcomunidad.ContribInfo, error) {
		var out vcomunidad.ContribInfo
		root, err := s.com.RootFiles(ctx, p.ID)
		if err != nil {
			return out, err // no se guarda: la próxima vez se vuelve a leer
		}
		for _, f := range community.FindCommunityFiles(root) {
			if !f.Present {
				continue
			}
			switch f.Key {
			case "guia":
				out.Guide = &vbase.GuideVM{Path: f.Path, Href: ref.Base() + "/comunidad/guia", FileHref: ref.Base() + "/archivo/" + f.Path}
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
	if err != nil {
		// Sin saber qué trae el proyecto no se pone lo heredado en su lugar.
		slog.WarnContext(ctx, "contribuir: no se pudieron leer los archivos de comunidad", "proyecto", p.ID, "error", err)
		return info
	}
	// Lo que falta aquí se toma del proyecto `perfil` de la organización, si quien mira lo puede ver (comunidad_estandares.go).
	if info.Guide == nil || info.Conduct == "" || info.Security == "" || info.Support == "" {
		for _, f := range cfileVMsIn(ctx, ref, s.communitySetOf(ctx, ref, u)) {
			if !f.Present || !f.Inherited {
				continue
			}
			switch f.Key {
			case "guia":
				if info.Guide == nil {
					info.Guide = &vbase.GuideVM{Path: f.Path, Href: f.Href, FileHref: f.Raw, From: f.From, FromHref: f.FromHref, Src: f.Src}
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
		if g.Src != nil {
			src = *g.Src
			st, err := s.loadStatus(ctx, src.Project)
			gtip = st.Tip
			if err != nil {
				gtip = 0
			}
		}
		g.HTML = ""
		if gtip > 0 {
			g.HTML = s.readme(ctx, src.Project, gtip, g.Path, dirOf(g.Path), vbase.CodeLinks{Base: src.Base(), Tx: gtip, AtTip: true})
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

// jigNeedsFork: el proyecto es público, quien mira no tiene rol en él y sin cuenta tampoco se clona. La sesión de «jig login»
// no lleva los públicos ajenos (tokens/exchange.go), así que con jig el único camino es derivarlo.
func (s *Server) jigNeedsFork(ctx context.Context, ref vbase.ProjectRef, u *store.User) bool {
	if ref.Project.Visibility != authz.VisPublic || s.cloneWithoutAccount(ctx, ref) != "" {
		return false
	}
	if u == nil {
		return true
	}
	actor := authz.ActorOf(*u)
	if actor.Admin && actor.IsHuman() {
		return false
	}
	has, err := s.authz.HasRole(ctx, actor, authz.ProjectRes(ref.Project))
	return err == nil && !has
}

// ---------- página «Cómo contribuir» ----------

func (s *Server) contribute(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "propuestas", textos.ComunidadGenteComoContribuir.T(ctx), vbase.Crumb{Label: textos.ComunidadGentePropuestas.T(ctx), Href: ref.Base() + "/propuestas"}, vbase.Crumb{Label: textos.ComunidadGenteComoContribuir.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcomunidad.ContribVM{Page: pg, Base: ref.Base(), Quotas: community.QuotasFor(community.LevelNew)}
	vm.CanPropose = s.can(ctx, u, authz.ProjectPropose, ref) && !vbase.ReceiveOnly(ctx)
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
			vm.Quotas, vm.Rep, vm.MyQuota, vm.Level = q, rep, true, community.LevelLabelIn(r.Context(), rep.Level)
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
	vm.Curl = contribCurl(ctx, vm.API, pg.Status.Tip)
	if remote := s.cfg.JigdRemoteURL(); s.jigFolders() && remote != "" {
		// Sin el paso del instalador: /install.sh no lo sirve toda instalación propia.
		vm.OtherMachine = onboarding.RemoteStepsIn(ctx, s.cfg.BaseURL, remote, ref.Base(), ref.Project.JigdProject)[2:4]
	}
	vm.CloneOpen = s.cloneWithoutAccount(ctx, ref) != ""
	vm.CanDerive = !vbase.CodeClosed(ctx) && vbase.Derivable(ref.Project) && (u == nil || s.canDerive(ctx, *u, ref))
	vm.NeedsFork = len(vm.OtherMachine) > 0 && !vbase.CodeClosed(ctx) && !vbase.ReceiveOnly(ctx) && s.jigNeedsFork(ctx, ref, u)
	if jhDir() != "" && !vbase.ReceiveOnly(ctx) && !vm.NeedsFork {
		vm.FromFolder = onboarding.ProposeStepsIn(ctx, s.cfg.BaseURL, slug)
		// Antes de proponer una carpeta hay que tenerla: sin estos pasos la página no decía de dónde sale jig.
		if remote := s.cfg.JigdRemoteURL(); remote != "" {
			vm.FromFolder = append(onboarding.FolderStepsIn(ctx, s.cfg.BaseURL, remote, ref.Project.JigdProject, vm.CloneOpen), vm.FromFolder...)
		}
	}
	vm.TokenHref = "/ajustes/tokens?" + url.Values{"nombre": {textos.ComunidadGentePropuestasA.T(ctx, slug)}, "permiso": {string(authz.ProjectRead), string(authz.ProjectPropose)}, "proyecto": {slug}}.Encode()
	if op, org := s.visibleOrigin(ctx, ref.Project, u); op != nil && !s.jd.ReceiveOnly(ctx, op.JigdProject) {
		vm.OriginName = org.Slug + "/" + op.Slug
		vm.OriginHref = vbase.ProjectRef{Org: *org, Project: *op}.Base() + "/propuestas/nueva?derivado=" + slug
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
	if res, err := s.issues.List(ctx, cp, q); err != nil {
		slog.ErrorContext(ctx, "contribuir: no se pudieron leer los issues", "proyecto", ref.Project.ID, "error", err)
		vm.StartersUnread = true
	} else {
		vm.StartersN = res.Total
		for i, it := range res.Items {
			if i >= 6 {
				break
			}
			vm.Starters = append(vm.Starters, vcomunidad.ContribItem{Title: it.Title, Href: vbase.IssueBase(ref, it.Number), Ref: "#" + strconv.Itoa(it.Number), Who: it.Author.Name, WhoAgent: it.Author.Kind == "agent", At: it.UpdatedAt, Comments: it.Comments})
		}
	}
	if items, err := s.props.List(ctx, ref.Project, proposals.ListFilter{State: proposals.StateOpen, Limit: 30}); err != nil {
		slog.ErrorContext(ctx, "contribuir: no se pudieron leer las propuestas", "proyecto", ref.Project.ID, "error", err)
		vm.OpenUnread = true
	} else {
		for _, it := range items {
			if u != nil && it.Author.ID == u.ID {
				continue
			}
			vm.OpenN++
			if len(vm.Open) < 5 {
				vm.Open = append(vm.Open, vcomunidad.ContribItem{Title: it.Title, Href: ref.Base() + "/propuestas/" + strconv.Itoa(it.Number), Ref: "#" + strconv.Itoa(it.Number), Who: it.Author.Handle, WhoAgent: it.Author.Kind == "agent", At: it.UpdatedAt})
			}
		}
	}
	s.touch(ref)
	s.render(w, r, http.StatusOK, vcomunidad.ContribPage(vm))
}

// contribCurl es un ejemplo real de crear una propuesta con la API. El token va en una variable de entorno, nunca escrito.
func contribCurl(ctx context.Context, api string, tip uint64) string {
	return "curl -sS -X POST '" + api + "' \\\n" +
		"  -H \"Authorization: Bearer $JIGHUB_TOKEN\" \\\n" +
		"  -H 'Content-Type: application/json' \\\n" +
		"  -d '{\n" +
		"    \"title\": \"" + textos.ComunidadGenteCurlTitulo.T(ctx) + "\",\n" +
		"    \"body\": \"" + textos.ComunidadGenteCurlCuerpo.T(ctx) + "\",\n" +
		"    \"base_tx\": " + strconv.FormatUint(tip, 10) + ",\n" +
		"    \"files\": [{\"path\": \"README.md\", \"content\": \"" + textos.ComunidadGenteCurlContenido.T(ctx) + "\"}]\n" +
		"  }'"
}

// propFormGuide añade al formulario de una propuesta nueva la guía del proyecto y sus plantillas.
func (s *Server) propFormGuide(ctx context.Context, ref vbase.ProjectRef, u *store.User, vm *vbase.PropFormVM) {
	info := s.contribInfo(ctx, ref, vm.Tip, u)
	vm.Guide, vm.Conduct = info.Guide, info.Conduct
	vm.Welcome = s.welcomeFor(ctx, ref, u, "", "", false)
	vm.ContribHref = ref.Base() + "/contribuir"
	vm.Templates = s.proposalTemplates(ctx, ref, u, vm.Tip)
}
