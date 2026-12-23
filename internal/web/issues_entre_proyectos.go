package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Issues entre proyectos de la misma organización: referencias `otro#12` (con visibilidad), cierre cruzado `fixes otro#12` y
// transferencia. Servicio: internal/issues (link.go, transfer.go). Guía: docs/ISSUES.md.

func init() {
	for k, v := range map[string][2]string{
		"issue-transferido":        {"ok", "Issue transferido. El de aquí quedó cerrado como «no se hará» y su dirección lleva al nuevo."},
		"issue-transfer-mismo":     {"aviso", "Elige otro proyecto: el issue ya está en este."},
		"issue-transfer-proyecto":  {"aviso", "Ese proyecto no existe en la organización o está archivado."},
		"issue-transfer-hecho":     {"aviso", "Ese issue ya se transfirió a otro proyecto."},
		"issue-transfer-cambio":    {"aviso", "El issue cambió mientras se transfería. Inténtalo otra vez."},
		"issue-transfer-permiso":   {"aviso", "Para transferir un issue necesitas poder entrar cambios (triaje) en los dos proyectos."},
		"issue-transfer-sin-valor": {"aviso", "Elige a qué proyecto se transfiere."},
	} {
		flashTexts[k] = v
	}
}

// withReadable pone en el contexto de la petición qué proyectos puede leer quien mira (conv.WithReadable): sin eso, una referencia
// a otro proyecto no se enlaza. Es la misma regla que s.canView: un proyecto que no se puede leer es como uno que no existe.
func (s *Server) withReadable(r *http.Request, u *store.User) *http.Request {
	actor := actorOf(u)
	if a, ok := ctxActor(r.Context()); ok { // petición con token: vale su alcance
		actor = a
	}
	var mu sync.Mutex
	known := map[uuid.UUID]bool{}
	f := func(ctx context.Context, id uuid.UUID) bool {
		mu.Lock()
		defer mu.Unlock()
		if v, ok := known[id]; ok {
			return v
		}
		ok := false
		if p, err := s.q.ProjectByID(ctx, id); err == nil {
			ok = s.authz.Can(ctx, actor, authz.ProjectRead, authz.ProjectRes(p))
		}
		known[id] = ok
		return ok
	}
	return s.withMember(r.WithContext(conv.WithReadable(r.Context(), f)), u)
}

// withMember pone en el contexto de qué proyectos es miembro quien mira (conv.WithMember): sin eso, `cola:` no encuentra nada.
func (s *Server) withMember(r *http.Request, u *store.User) *http.Request {
	actor := actorOf(u)
	if a, ok := ctxActor(r.Context()); ok { // petición con token: vale su alcance
		actor = a
	}
	return r.WithContext(conv.WithMember(r.Context(), func(ctx context.Context, id uuid.UUID) bool {
		p, err := s.q.ProjectByID(ctx, id)
		return err == nil && s.authz.Member(ctx, actor, authz.ProjectRes(p))
	}))
}

// landBase es la ruta del proyecto de un land o de un issue: el de la página si `slug` está vacío, o el de otro proyecto de la
// organización.
func landBase(ref *ProjectRef, slug string) string {
	if slug == "" {
		return ref.Base()
	}
	return "/" + ref.Org.Slug + "/" + slug
}

// landLabel es cómo se escribe un land desde la página: `@12`, o `otro@12` si es de otro proyecto.
func landLabel(slug string, tx uint64) string { return slug + "@" + strconv.FormatUint(tx, 10) }

// landHref es la dirección del land `tx` de ese proyecto.
func landHref(ref *ProjectRef, slug string, tx uint64) string {
	return landBase(ref, slug) + "/cambio/" + strconv.FormatUint(tx, 10)
}

// issueHref es la dirección del issue `n` de ese proyecto.
func issueHref(ref *ProjectRef, slug string, n int) string {
	return landBase(ref, slug) + "/issues/" + strconv.Itoa(n)
}

// itemLabel es cómo se escribe un issue desde la página: `#12`, o `otro#12`.
func itemLabel(slug string, n int) string { return slug + "#" + strconv.Itoa(n) }

// eventProject es el proyecto de otro land (o issue) que nombra un evento; vacío si es el mismo o se ocultó.
func eventProject(e conv.Event) string { return str(e.Data["project"]) }

// eventHidden dice si el evento nombraba algo de un proyecto que quien mira no puede leer (issues.Service.Redact).
func eventHidden(e conv.Event) bool {
	b, _ := e.Data["hidden"].(bool)
	return b
}

// eventStrings lee una lista de textos de los datos de un evento (viene de JSON).
func eventStrings(v any) []string {
	var out []string
	switch l := v.(type) {
	case []string:
		return l
	case []any:
		for _, x := range l {
			if t, ok := x.(string); ok {
				out = append(out, t)
			}
		}
	}
	return out
}

// releasedText escribe las relaciones que una transferencia soltó, con los números del proyecto de origen.
func releasedText(project string, v any) string {
	list, _ := v.([]any)
	var out []string
	for _, x := range list {
		m, _ := x.(map[string]any)
		n := int(eventUint(m["n"]))
		what := map[string]string{"parent": "padre", "child": "sub-issue", "blocked_by": "bloqueado por", "blocks": "bloquea a"}[str(m["rel"])]
		if n == 0 || what == "" {
			continue
		}
		out = append(out, what+" "+itemLabel(project, n))
	}
	return strings.Join(out, ", ")
}

// revertLabel nombra el land que revirtió a otro: el número, de este proyecto o del otro; sin nombre si no se puede leer.
func revertLabel(l issues.LandLink) string {
	if l.Hidden {
		return "un cambio posterior"
	}
	return landLabel(l.Project, l.RevertedBy)
}

// TransferTarget es un proyecto al que se puede transferir el issue.
type TransferTarget struct {
	Slug, Name, Visibility, JigdProject string
}

// transferTargets son los proyectos de la organización donde quien mira puede entrar cambios (triaje): los candidatos a
// destino, sin el actual ni los archivados.
func (s *Server) transferTargets(ctx context.Context, ref ProjectRef, u *store.User) []TransferTarget {
	all, err := s.authz.VisibleProjects(ctx, actorOf(u))
	if err != nil {
		return nil
	}
	var out []TransferTarget
	for _, p := range all {
		if p.OrgID != ref.Org.ID || p.ID == ref.Project.ID || p.ArchivedAt.Valid || p.IssuesOff {
			continue
		}
		if !s.can(ctx, u, authz.ProjectLand, ProjectRef{Org: ref.Org, Project: p}) {
			continue
		}
		out = append(out, TransferTarget{Slug: p.Slug, Name: p.Name, Visibility: p.Visibility, JigdProject: p.JigdProject})
	}
	return out
}

// issueTransfer lleva el issue a otro proyecto de la misma organización (POST issues/{n}/transferir). Hace falta project.land en
// los dos: en el de origen lo comprueba s.writer; el destino, aquí.
func (s *Server) issueTransfer(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	slug := r.FormValue("proyecto")
	if slug == "" {
		s.issueBack(w, r, ref, i, nil, "issue-transfer-sin-valor", "gestion")
		return
	}
	dest, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: ref.Org.ID, Slug: slug})
	if err != nil || !s.canView(ctx, dest, &u) {
		s.issueBack(w, r, ref, i, issues.ErrTransferProject, "", "gestion") // un proyecto que no se puede leer es como uno que no existe
		return
	}
	destRef := ProjectRef{Org: ref.Org, Project: dest}
	if !s.can(ctx, &u, authz.ProjectLand, destRef) {
		s.issueBack(w, r, ref, i, nil, "issue-transfer-permiso", "gestion")
		return
	}
	res, err := s.issues.Transfer(ctx, convProject(ref), i.Number, convProject(destRef), convActor(u))
	if err != nil {
		s.issueBack(w, r, ref, i, err, "", "gestion")
		return
	}
	s.auditIssueTransfer(ctx, r, ref, destRef, i.Number, res.Issue.Number, authz.ActorOf(u))
	s.setFlash(w, "issue-transferido")
	http.Redirect(w, r, issueBase(destRef, res.Issue.Number), http.StatusSeeOther)
}

func (s *Server) auditIssueTransfer(ctx context.Context, r *http.Request, from, to ProjectRef, fromN, toN int, actor authz.Actor) {
	s.audit.Log(ctx, audit.Event{
		OrgID: &from.Org.ID, Action: audit.IssueTransferred, ResourceKind: "issue", IP: clientIP(r),
		ResourceID: from.Org.Slug + "/" + from.Project.Slug + "#" + strconv.Itoa(fromN),
		Detail:     map[string]any{"destino": to.Org.Slug + "/" + to.Project.Slug + "#" + strconv.Itoa(toN)},
	}.By(actor))
}

// transferErrFlash traduce los errores de la transferencia.
func transferErrFlash(err error) string {
	switch {
	case errors.Is(err, issues.ErrTransferSame):
		return "issue-transfer-mismo"
	case errors.Is(err, issues.ErrTransferProject):
		return "issue-transfer-proyecto"
	case errors.Is(err, issues.ErrTransferred):
		return "issue-transfer-hecho"
	case errors.Is(err, issues.ErrTransferChanged):
		return "issue-transfer-cambio"
	}
	return ""
}

// visibilityEs es la visibilidad de un proyecto en palabras.
func visibilityEs(v string) string {
	switch v {
	case "public":
		return "público"
	case "private":
		return "privado"
	}
	return v
}

// transferOriginal es lo que se añade al enlace de un evento de transferencia: el del issue de origen necesita `?original`, porque
// su dirección redirige al nuevo.
func transferOriginal(e conv.Event) string {
	if e.Kind == "transferred_in" {
		return "?original"
	}
	return ""
}
