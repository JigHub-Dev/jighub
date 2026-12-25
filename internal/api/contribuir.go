package api

// Lo que un proyecto pide a quien va a contribuir, en una sola llamada: sus archivos de comunidad (con la misma herencia del
// proyecto `perfil` que la web), las plantillas de propuesta y quién puede proponer. Es lo que un agente lee antes de tocar nada.

import (
	"context"
	"net/http"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/nombres"
	"jighub/internal/store"
)

// maxContribText es lo que se entrega de cada archivo.
const maxContribText = 32 << 10

// orgProfileProject es el proyecto de la organización del que se heredan los archivos que faltan (web: perfilProject).
const orgProfileProject = "perfil"

type contribFileJSON struct {
	Key  string `json:"key,omitempty"` // guia, agentes, conducta, seguridad o soporte
	Path string `json:"path"`
	From string `json:"from,omitempty"` // org/perfil si se hereda
	Text string `json:"text,omitempty"` // falta si no es texto o no cabe
}

type contributingJSON struct {
	ProposalsWho          string             `json:"proposals_who"`
	RequiresAcceptedIssue bool               `json:"requires_accepted_issue"`
	Files                 []contribFileJSON  `json:"files"`
	Templates             []propTemplateJSON `json:"templates"`            // plantillas de propuesta
	DiscussionTemplates   []discTemplateJSON `json:"discussion_templates"` // texto con el que empieza cada categoría
	FirstTime             bool               `json:"first_time,omitempty"` // quien llama es nuevo en el proyecto
	Welcome               *contribFileJSON   `json:"welcome,omitempty"`    // el saludo del proyecto a quien llega
	Participation         participationJSON  `json:"participation"`        // cómo está la moderación ahora
	// Route, con cuenta: cómo entra un cambio de quien llama: direct, propose (queda como propuesta) o none.
	Route string `json:"route,omitempty"`
}

type participationJSON struct {
	CommentsFromOutside    bool                        `json:"comments_from_outside"`
	DiscussionsFromOutside bool                        `json:"discussions_from_outside"`
	Limits                 []community.ActiveLimitInfo `json:"limits"`              // límites temporales vigentes
	OpenCaps               *openCapsJSON               `json:"open_caps,omitempty"` // topes de abiertos a la vez para quien no es del proyecto
	// OrgOpenCaps son los de toda la organización, entre todos sus proyectos: valen además de los del proyecto.
	OrgOpenCaps *openCapsJSON         `json:"org_open_caps,omitempty"`
	You         *participationYouJSON `json:"you,omitempty"` // con cuenta: lo que puedes ahora
}

type participationYouJSON struct {
	Comment    bool     `json:"comment"`
	Propose    bool     `json:"propose"`
	Discussion bool     `json:"discussion"`
	Why        []string `json:"why,omitempty"` // lo que frena cada cosa
	// Open es cuántas cosas abiertas cuentan contra los topes (tú y tus agentes); solo si hay topes y no eres del proyecto.
	Open *openCapsJSON `json:"open,omitempty"`
	// OrgOpen es lo mismo entre los proyectos de la organización; solo si ella pone topes y no eres del proyecto.
	OrgOpen *openCapsJSON `json:"org_open,omitempty"`
}

type discTemplateJSON struct {
	Category string `json:"category"` // lo que se manda en `category` al abrir la discusión
	Path     string `json:"path"`
	From     string `json:"from,omitempty"` // org/perfil si se hereda; `path` es de ese proyecto
	Body     string `json:"body"`
}

type propTemplateJSON struct {
	Template string `json:"template"` // lo que se manda en `template` al proponer
	Name     string `json:"name"`
	About    string `json:"about,omitempty"`
	Path     string `json:"path"`
	From     string `json:"from,omitempty"` // org/perfil si se hereda; `path` es de ese proyecto
	Body     string `json:"body"`
}

// templatesFor son las plantillas de propuesta que valen en p para quien llama: las suyas o, si no trae ninguna, las del proyecto
// `perfil` de su organización, siempre que lo pueda leer.
func (a *API) templatesFor(ctx context.Context, c caller, p store.Project, root map[string]string) []community.ProposalTemplate {
	if community.HasProposalTemplates(root) || nombres.SameProject(p.Slug, orgProfileProject) {
		return a.proposalTemplates(ctx, p, root)
	}
	org, err := a.d.Q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return nil
	}
	pr, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: orgProfileProject})
	if err != nil || pr.ID == p.ID || pr.JigdDoubtMs != nil || !a.can(ctx, c, authz.ProjectRead, pr) {
		return nil
	}
	profile, err := a.com.Com.RootFiles(ctx, pr.ID)
	if err != nil {
		return nil
	}
	return community.InheritedTemplates(a.proposalTemplates(ctx, pr, profile), org.Slug+"/"+pr.Slug)
}

// proposalTemplates lee las plantillas de propuesta de la punta del tronco.
func (a *API) proposalTemplates(ctx context.Context, p store.Project, root map[string]string) []community.ProposalTemplate {
	return community.ProposalTemplates(root, func(path string) (string, bool) {
		text := a.contribText(ctx, p, path)
		return text, text != ""
	})
}

func (a *API) registerContributing() {
	a.handle("GET /api/v1/projects/{org}/{project}/contributing", a.any(a.contributing))
}

func init() {
	docs["GET "+projectGroup+"/contributing"] = opDoc{Tag: tCodigo, Summary: "Cómo contribuir a un proyecto", Public: true, Perm: authz.ProjectRead, Resp: contributingJSON{},
		Desc: "La guía, la política de agentes, el código de conducta, la política de seguridad y el soporte que el proyecto tiene en la punta del tronco (o hereda del proyecto `perfil` de su organización), las plantillas de propuesta y las de discusión por categoría (las suyas o, si no trae ninguna, las de `perfil`), y quién puede proponer. `welcome` es el saludo del proyecto a quien llega (`.jighub/bienvenida.md`) y `first_time` dice si quien llama todavía no ha contribuido aquí. En `participation`, los límites de interacción vigentes (del proyecto y de su organización), los topes de abiertos a la vez (`open_caps`), lo que puedes hacer tú ahora y cuántas cosas abiertas cuentan contra esos topes (`you.open`). `route` dice cómo entra un cambio de quien llama: `direct`, `propose` (con `POST …/commits` queda como propuesta; también se propone desde un derivado) o `none`, que también sale cuando entrarías directo pero ahora no se puede (congelación, horario, parada o solo lectura: `GET …/land-status` dice por qué). Léelo antes de proponer un cambio."}
}

// contribText lee un archivo de la punta del tronco; lo que no se puede leer o no es texto queda vacío.
func (a *API) contribText(ctx context.Context, p store.Project, path string) string {
	return a.textUpTo(ctx, p, path, maxContribText)
}

// textUpTo es contribText con otro tope.
func (a *API) textUpTo(ctx context.Context, p store.Project, path string, most int) string {
	if a.t.JD == nil {
		return ""
	}
	b, _, err := a.t.JD.ReadFile(ctx, p.JigdProject, 0, path, int64(most))
	if err != nil || !utf8.Valid(b) || strings.ContainsRune(string(b), 0) {
		return ""
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// communityFiles decide de dónde sale cada archivo de comunidad de p para quien llama. Se hereda solo si puede leer el
// proyecto `perfil`, que entonces se devuelve; root es la raíz de p.
func (a *API) communityFiles(ctx context.Context, c caller, org store.Organization, p store.Project, root map[string]string) ([]community.ResolvedFile, *store.Project) {
	var profile *store.Project
	var inherited []community.FoundFile
	if !nombres.SameProject(p.Slug, orgProfileProject) {
		pr, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: orgProfileProject})
		if err == nil && pr.ID != p.ID && pr.JigdDoubtMs == nil && a.can(ctx, c, authz.ProjectRead, pr) {
			if files, err := a.com.Com.RootFiles(ctx, pr.ID); err == nil {
				profile, inherited = &pr, community.FindCommunityFiles(files)
			}
		}
	}
	return community.ResolveFiles(community.FindCommunityFiles(root), inherited), profile
}

func (a *API) contributing(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	ctx := r.Context()
	root, err := a.com.Com.RootFiles(ctx, p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos del proyecto.")
		return
	}
	policy, err := a.com.Com.PolicyOf(ctx, p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas de participación.")
		return
	}
	part, err := a.participation(ctx, c, p, policy)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas de participación.")
		return
	}
	files, profile := a.communityFiles(ctx, c, org, p, root)
	out := contributingJSON{ProposalsWho: policy.ProposalsWho, RequiresAcceptedIssue: policy.RequiresAcceptedIssue, Files: []contribFileJSON{}, Templates: []propTemplateJSON{}, DiscussionTemplates: []discTemplateJSON{}, Participation: part}
	for _, f := range files {
		if !f.Present || f.Key == "readme" || f.Key == "licencia" {
			continue
		}
		j, source := contribFileJSON{Key: f.Key, Path: f.Path}, p
		if f.Inherited && profile != nil {
			source, j.From = *profile, org.Slug+"/"+profile.Slug
		}
		j.Text = a.contribText(ctx, source, f.Path)
		out.Files = append(out.Files, j)
	}
	for _, t := range a.templatesFor(ctx, c, p, root) {
		out.Templates = append(out.Templates, propTemplateJSON{Template: t.Slug, Name: t.Name, About: t.About, Path: t.Path, From: t.From, Body: t.Body})
	}
	if !c.actor.IsAnonymous() {
		out.FirstTime, err = a.com.Com.Newcomer(ctx, c.actor, p, "", "")
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer tu relación con el proyecto.")
			return
		}
	}
	if path := root[community.WelcomeFile]; path != "" {
		out.Welcome = &contribFileJSON{Path: path, Text: a.contribText(ctx, p, path)}
	} else if profile != nil {
		if files, err := a.com.Com.RootFiles(ctx, profile.ID); err == nil && files[community.WelcomeFile] != "" {
			out.Welcome = &contribFileJSON{Path: files[community.WelcomeFile], From: org.Slug + "/" + profile.Slug, Text: a.contribText(ctx, *profile, files[community.WelcomeFile])}
		}
	}
	if p.DiscussionsOn {
		source, sourceRoot, from := p, root, ""
		if !community.HasDiscussionTemplates(root) && profile != nil {
			if files, err := a.com.Com.RootFiles(ctx, profile.ID); err == nil {
				source, sourceRoot, from = *profile, files, org.Slug+"/"+profile.Slug
			}
		}
		list, _ := community.DiscussionTemplates(sourceRoot, func(path string) (string, bool) {
			text := a.textUpTo(ctx, source, path, issues.MaxTemplateFile)
			return text, text != ""
		})
		for _, t := range list {
			out.DiscussionTemplates = append(out.DiscussionTemplates, discTemplateJSON{Category: t.Category, Path: t.Path, From: from, Body: t.Body})
		}
	}
	if y := part.You; y != nil {
		switch {
		case p.ArchivedAt.Valid:
			out.Route = "none"
		case a.writesDirect(ctx, c, p):
			out.Route = "direct"
			// Con un freno puesto, POST …/commits no lo pasa a propuesta: contesta que ahora no.
			if a.gate != nil && a.gate.PuedeEntrar(ctx, c.actor, p) != nil {
				out.Route = "none"
			}
		case y.Propose && a.can(ctx, c, authz.ProjectPropose, p):
			out.Route = "propose"
		default:
			out.Route = "none"
		}
	}
	ok(w, out)
}

// participation dice cómo está la moderación del proyecto y, a quien tiene cuenta, qué puede hacer ahora. Lo que es del proyecto se
// mide como en gateWrite: un token que no puede cambiar los ajustes no hereda lo de quien mantiene.
func (a *API) participation(ctx context.Context, c caller, p store.Project, policy community.Policy) (participationJSON, error) {
	out := participationJSON{CommentsFromOutside: policy.CommentsNonMembers, DiscussionsFromOutside: policy.OutsideDiscussions()}
	var err error
	if out.Limits, err = a.com.Com.ActiveLimits(ctx, p); err != nil {
		return out, err
	}
	caps, err := a.com.Com.OpenCapsOf(ctx, p.ID)
	if err != nil {
		return out, err
	}
	if caps.Any() {
		j := openCapsOut(caps)
		out.OpenCaps = &j
	}
	orgCaps, err := a.com.Com.OrgOpenCapsOf(ctx, p.OrgID)
	if err != nil {
		return out, err
	}
	if orgCaps.Any() {
		j := openCapsOut(orgCaps)
		out.OrgOpenCaps = &j
	}
	if c.actor.IsAnonymous() {
		return out, nil
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return out, err
	}
	var member, maintainer bool
	if a.com.Access != nil {
		member, maintainer = a.com.Access(ctx, u, p)
	}
	if maintainer && !a.can(ctx, c, authz.ProjectSettings, p) {
		mine := authz.ActorOf(u)
		mine.Admin = false
		maintainer, member = false, a.d.Authz.Member(ctx, mine, authz.ProjectRes(p))
	}
	can, why, err := a.com.Com.MayParticipate(ctx, p, u, member || maintainer)
	if err != nil {
		return out, err
	}
	out.You = &participationYouJSON{Comment: can[community.ActComment], Propose: can[community.ActPropose], Discussion: can[community.ActDiscussion] && p.DiscussionsOn, Why: why}
	if caps.Any() && !member && !maintainer {
		n, err := a.com.Com.OpenCountOf(ctx, p, u)
		if err != nil {
			return out, err
		}
		j := openCapsOut(n)
		out.You.Open = &j
	}
	if orgCaps.Any() && !member && !maintainer {
		n, err := a.com.Com.OrgOpenCountOf(ctx, p.OrgID, u)
		if err != nil {
			return out, err
		}
		j := openCapsOut(n)
		out.You.OrgOpen = &j
	}
	return out, nil
}
