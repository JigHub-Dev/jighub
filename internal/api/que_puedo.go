package api

// «Qué puedo hacer aquí»: lo que un agente (o una persona) pregunta al llegar a un proyecto, en una sola llamada. No decide
// nada nuevo: los permisos salen de authz con el token de quien llama, los «no» de los mismos textos que un 403, la forma de
// contribuir de las reglas de participación y las tareas de la lista de issues para empezar.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/labels"
	"jighub/internal/store"
)

// hereActions son las acciones de un proyecto que se contestan, de la que menos pide a la que más.
var hereActions = []authz.Action{authz.ProjectRead, authz.ProjectComment, authz.ProjectPropose, authz.ProjectLand, authz.ProjectChecks,
	authz.ProjectDeploy, authz.ProjectApprove, authz.ProjectSettings}

// hereStarters es cuántas tareas para empezar se enseñan; todas, en GET /starters?proyecto=.
const hereStarters = 5

// herePeopleActions son las que se miran para decir qué decide solo una persona: salen las que authz reserva y ningún agente
// puede llevar marcadas.
var herePeopleActions = []authz.Action{authz.ProjectAccess, authz.ProjectDelete, authz.ProjectExport, authz.ProjectCredentials,
	authz.ProjectSecurityReports, authz.ProjectTasksRun, authz.IssuesExport, authz.IssuesImport}

// herePeopleAlso es lo que no es un permiso de proyecto y aun así hace solo una persona.
var herePeopleAlso = []string{
	"Aprobar un cambio retenido en una zona protegida",
	"Borrar una imagen de la wiki",
	"Borrar un webhook, el envío a otro repositorio, una colección o el gasto anotado",
	"Dejar de exigir: publicar el sitio sin verde, desbloquear una conversación o quitar una propiedad obligatoria",
	"Crear tokens y agentes, y cambiar de responsable a un agente",
	"Fusionar etiquetas", "Eliminar para siempre lo que está en la papelera", "Quitar de una propiedad un valor que hay puesto",
	"Quitar la pausa de un agente",
	"Poner o levantar un presupuesto de tokens",
	"Poner o quitar una congelación",
	"Reportar, bloquear y moderar",
}

func peopleOnly() []string {
	out := []string{}
	for _, act := range herePeopleActions {
		if authz.NeedsOf(act).HumanOnly && !authz.IsTokenMarked(act) {
			out = append(out, authz.ActionLabel(act))
		}
	}
	return append(out, herePeopleAlso...)
}

type hereYouJSON struct {
	Handle      string `json:"handle"`
	Kind        string `json:"kind"`
	Responsible string `json:"responsible,omitempty"`
}

type hereActionJSON struct {
	Permission string `json:"permission"`
	Label      string `json:"label"`
}

type hereDeniedJSON struct {
	Permission string `json:"permission"`
	Label      string `json:"label"`
	// Reason: account (sin token), archived, moderation, linked_receive_only (enlazado por jig push), person_only, token_permission, token_scope, role, blocked (una
	// política o un freno) o instance_admin.
	Reason string `json:"reason"`
	How    string `json:"how,omitempty"`
	// NeedsRole es el rol que pide, si además a la cuenta no le alcanza.
	NeedsRole string `json:"needs_role,omitempty"`
}

type hereContributeJSON struct {
	ProposalsWho          string `json:"proposals_who,omitempty"`
	RequiresAcceptedIssue bool   `json:"requires_accepted_issue"`
	// Jig: desde dónde se trabaja con jig: `server`, `remote` o `none` (solo web y API).
	Jig         string            `json:"jig"`
	Issues      bool              `json:"issues"`
	Discussions bool              `json:"discussions"`
	Guides      []contribFileJSON `json:"guides"` // sin el texto: léelo con …/contributing
}

type hereStarterJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	URL    string `json:"url"`
}

type hereJSON struct {
	Project    string             `json:"project"`
	Visibility string             `json:"visibility"`
	Archived   bool               `json:"archived,omitempty"`
	You        *hereYouJSON       `json:"you,omitempty"`
	Role       string             `json:"role,omitempty"`
	Can        []hereActionJSON   `json:"can"`
	Cannot     []hereDeniedJSON   `json:"cannot"`
	Contribute hereContributeJSON `json:"contribute"`
	Starters   []hereStarterJSON  `json:"starters"`
	PeopleOnly []string           `json:"people_only"`
	// OrgOwners son las personas dueñas de la organización; solo para quien puede ver sus miembros.
	OrgOwners []string `json:"org_owners,omitempty"`
}

var hereRoute = "GET " + projectGroup + "/what-can-i-do"

func init() {
	docs[hereRoute] = opDoc{Tag: tProys, Summary: "Qué puedo hacer aquí", Public: true, Perm: authz.ProjectRead, Resp: hereJSON{},
		Desc: "Para quien llega a un proyecto, en una llamada: su rol, qué puede y qué no con este token (y cómo se consigue), cómo se contribuye, hasta cinco issues para empezar y lo que solo puede hacer una persona. No da permisos: cuenta los que hay. Si ahora mismo se pueden entrar cambios (horarios y otros frenos) lo dice `…/land-status`."}
}

func (a *API) registerHere() { a.handle(hereRoute, a.any(a.whatCanIDo)) }

func (a *API) whatCanIDo(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	out := hereJSON{Project: org.Slug + "/" + p.Slug, Visibility: p.Visibility, Archived: p.ArchivedAt.Valid,
		Can: []hereActionJSON{}, Cannot: []hereDeniedJSON{}, Starters: []hereStarterJSON{}, PeopleOnly: peopleOnly(),
		Contribute: hereContributeJSON{Jig: "none", Issues: !p.IssuesOff, Discussions: p.DiscussionsOn, Guides: []contribFileJSON{}}}
	switch {
	case a.jigAccess.Folders:
		out.Contribute.Jig = "server"
	case a.jigAccess.Remote != "":
		out.Contribute.Jig = "remote"
	}
	var viewer *store.User
	if !c.actor.IsAnonymous() {
		you, u, err := a.hereYou(ctx, c)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		out.You, viewer = you, u
		if role, err := a.d.Authz.ProjectRole(ctx, c.actor, authz.ProjectRes(p)); err == nil {
			out.Role = string(role)
		}
		out.OrgOwners = a.orgOwners(ctx, c, org)
	}

	var moderated participationJSON
	if a.com.Com != nil {
		policy, err := a.com.Com.PolicyOf(ctx, p.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas de participación.")
			return
		}
		if moderated, err = a.participation(ctx, c, p, policy); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas de participación.")
			return
		}
		out.Contribute.ProposalsWho, out.Contribute.RequiresAcceptedIssue = policy.ProposalsWho, policy.RequiresAcceptedIssue
		root, err := a.com.Com.RootFiles(ctx, p.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos del proyecto.")
			return
		}
		files, profile := a.communityFiles(ctx, c, org, p, root)
		for _, f := range files {
			if !f.Present || f.Key == "readme" || f.Key == "licencia" {
				continue
			}
			j := contribFileJSON{Key: f.Key, Path: f.Path}
			if f.Inherited && profile != nil {
				j.From = org.Slug + "/" + profile.Slug
			}
			out.Contribute.Guides = append(out.Contribute.Guides, j)
		}
	}

	recibe := p.JigdUnlinkedName == nil && a.t.JD.ReceiveOnlyNow(ctx, p.JigdProject) // enlazado: su código solo entra desde el origen
	for _, act := range hereActions {
		if denied, no := a.hereDenial(ctx, c, p, act, moderated.You, recibe); no {
			out.Cannot = append(out.Cannot, denied)
			continue
		}
		out.Can = append(out.Can, hereActionJSON{Permission: string(act), Label: authz.ActionLabel(act)})
	}
	hereSaid(w, out.Can, out.Cannot, out.PeopleOnly)

	if a.com.Com != nil && !p.IssuesOff && !p.ArchivedAt.Valid {
		q := community.StarterQuery{Label: labels.FirstChange, Project: &p.ID, Limit: hereStarters}
		if viewer != nil {
			if viewer.Kind == "agent" {
				q.Label = labels.AgentReady
			}
			rootUser := community.Root(*viewer)
			q.Viewer = &rootUser
		}
		res, err := a.com.Com.Starters(ctx, q)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		for _, it := range res.Items {
			if len(out.Starters) == hereStarters {
				break
			}
			out.Starters = append(out.Starters, hereStarterJSON{Number: int(it.Number), Title: it.Title,
				URL: a.webURL("/" + it.OrgSlug + "/" + it.ProjectSlug + "/issues/" + strconv.Itoa(int(it.Number)))})
		}
	}
	ok(w, out)
}

// hereSaid dice en el idioma de quien llama los nombres de las acciones y cómo conseguir lo que falta.
func hereSaid(w http.ResponseWriter, can []hereActionJSON, cannot []hereDeniedJSON, peopleOnly []string) {
	saidAll(w, peopleOnly)
	for i := range can {
		can[i].Label = said(w, can[i].Label)
	}
	for i := range cannot {
		cannot[i].Label, cannot[i].How = said(w, cannot[i].Label), said(w, cannot[i].How)
	}
}

// hereDenial dice si la acción se le niega a quien llama y por qué. Lo que se apagó o se frenó en el proyecto va antes que el
// permiso: con archivado o un límite de interacción, tener el rol no basta.
func (a *API) hereDenial(ctx context.Context, c caller, p store.Project, act authz.Action, moderated *participationYouJSON, recibe bool) (hereDeniedJSON, bool) {
	d := hereDeniedJSON{Permission: string(act), Label: authz.ActionLabel(act)}
	allowed := a.can(ctx, c, act, p)
	switch {
	case recibe && act == authz.ProjectLand: // proyecto enlazado: el cambio llega con la subida desde el origen
		d.Reason, d.How = authz.ReceiveOnlyCode, authz.ReceiveOnlyPhrase
	case recibe && act == authz.ProjectPropose: // ni se abren propuestas: nunca podrían unirse
		d.Reason, d.How = authz.ReceiveOnlyCode, authz.ReceiveOnlyProposalPhrase
	case c.actor.IsAnonymous() && (!allowed || act != authz.ProjectRead):
		d.Reason, d.How = "account", "Sin cuenta solo se lee. Entra con un token."
	case allowed && p.ArchivedAt.Valid && act != authz.ProjectRead:
		d.Reason, d.How = "archived", msgArchived
	case allowed && moderated != nil && (act == authz.ProjectComment && !moderated.Comment || act == authz.ProjectPropose && !moderated.Propose):
		d.Reason, d.How = "moderation", strings.Join(moderated.Why, " ")
	case !allowed:
		why, short := a.whyNot(ctx, c, act, authz.ProjectRes(p))
		d.Reason, d.How, d.NeedsRole = why.Reason, why.How, short
	default:
		return d, false
	}
	return d, true
}
