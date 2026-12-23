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
}

type discTemplateJSON struct {
	Category string `json:"category"` // lo que se manda en `category` al abrir la discusión
	Path     string `json:"path"`
	Body     string `json:"body"`
}

type propTemplateJSON struct {
	Template string `json:"template"` // lo que se manda en `template` al proponer
	Name     string `json:"name"`
	About    string `json:"about,omitempty"`
	Path     string `json:"path"`
	Body     string `json:"body"`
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
		Desc: "La guía, la política de agentes, el código de conducta, la política de seguridad y el soporte que el proyecto tiene en la punta del tronco (o hereda del proyecto `perfil` de su organización), las plantillas de propuesta y las de discusión por categoría, y quién puede proponer. Léelo antes de proponer un cambio."}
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
	// Se hereda solo si quien llama puede leer el proyecto `perfil`.
	var profile store.Project
	var inherited []community.FoundFile
	if !nombres.SameProject(p.Slug, orgProfileProject) {
		pr, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: orgProfileProject})
		if err == nil && pr.ID != p.ID && pr.JigdDoubtMs == nil && a.can(ctx, c, authz.ProjectRead, pr) {
			if files, err := a.com.Com.RootFiles(ctx, pr.ID); err == nil {
				profile, inherited = pr, community.FindCommunityFiles(files)
			}
		}
	}
	out := contributingJSON{ProposalsWho: policy.ProposalsWho, RequiresAcceptedIssue: policy.RequiresAcceptedIssue, Files: []contribFileJSON{}, Templates: []propTemplateJSON{}, DiscussionTemplates: []discTemplateJSON{}}
	for _, f := range community.ResolveFiles(community.FindCommunityFiles(root), inherited) {
		if !f.Present || f.Key == "readme" || f.Key == "licencia" {
			continue
		}
		j, source := contribFileJSON{Key: f.Key, Path: f.Path}, p
		if f.Inherited {
			source, j.From = profile, org.Slug+"/"+profile.Slug
		}
		j.Text = a.contribText(ctx, source, f.Path)
		out.Files = append(out.Files, j)
	}
	for _, t := range a.proposalTemplates(ctx, p, root) {
		out.Templates = append(out.Templates, propTemplateJSON{Template: t.Slug, Name: t.Name, About: t.About, Path: t.Path, Body: t.Body})
	}
	if p.DiscussionsOn {
		list, _ := community.DiscussionTemplates(root, func(path string) (string, bool) {
			text := a.textUpTo(ctx, p, path, issues.MaxTemplateFile)
			return text, text != ""
		})
		for _, t := range list {
			out.DiscussionTemplates = append(out.DiscussionTemplates, discTemplateJSON{Category: t.Category, Path: t.Path, Body: t.Body})
		}
	}
	ok(w, out)
}
