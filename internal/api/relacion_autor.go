package api

// Con quién hablas (web: la palabra junto al nombre): qué es una cuenta de un proyecto, para quien lo atiende desde un programa.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// relationsMax acota las cuentas de una petición.
const relationsMax = 20

type authorRelationJSON struct {
	User     string `json:"user"`
	Relation string `json:"relation"` // maintains | member | contributor | first_time; vacío: nada que decir
	Label    string `json:"label,omitempty"`
	AgentOf  string `json:"agent_of,omitempty"` // de un agente, quién responde por él
}

type authorRelationsJSON struct {
	Data []authorRelationJSON `json:"data"`
}

func init() {
	docs["GET "+projectGroup+"/relations"] = opDoc{Tag: tProys, Summary: "Qué es una cuenta de un proyecto", Public: true, Perm: authz.ProjectRead, Resp: authorRelationsJSON{},
		Query: []Param{
			{Name: "user", In: "query", Type: "string", Desc: "Nombre de la cuenta; se repite, 20 como mucho."},
			{Name: "subject", In: "query", Type: "string", Desc: "`issue/N`, `proposal/N` o `discussion/N`: dice además si eso es lo primero que escribe aquí."},
		},
		Desc: "Lo mismo que la página pone junto al nombre, y solo lo que quien pregunta puede saber. `agent_of` es quien responde por un agente que se ve aquí o que aparece ante cualquiera; una organización, solo si se te puede enseñar. Una cuenta que no existe sale sin relación."}
}

// relationSubject parte `issue/3`; sin sujeto vale.
func relationSubject(s string) (kind, key string, good bool) {
	if s == "" {
		return "", "", true
	}
	kind, key, _ = strings.Cut(s, "/")
	n, err := strconv.Atoi(key)
	if err != nil || n < 1 || kind != "issue" && kind != "proposal" && kind != "discussion" {
		return "", "", false
	}
	return kind, strconv.Itoa(n), true
}

func (a *API) authorRelations(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	names := r.URL.Query()["user"]
	kind, key, valid := relationSubject(r.URL.Query().Get("subject"))
	if len(names) == 0 || len(names) > relationsMax || !valid {
		fail(w, http.StatusBadRequest, "bad_request", "Di de 1 a 20 cuentas en `user`; `subject`, si va, es issue/N, proposal/N o discussion/N.")
		return
	}
	rows, err := a.relationRows(r.Context(), c, com, p, kind, key, names)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ok(w, authorRelationsJSON{Data: rows})
}

// authorRelationInto añade al detalle de un issue lo de quien lo abrió, si se pide (`author_relation`): lo mismo que
// GET …/relations, sin una segunda petición. Como allí, si no se puede saber, el issue sale igual.
func (a *API) authorRelationInto(r *http.Request, c caller, p store.Project, j *issueJSON) {
	if r.URL.Query().Get("author_relation") != "true" || a.com.Com == nil || j.Author.Handle == "" {
		return
	}
	rows, err := a.relationRows(r.Context(), c, a.com.Com, p, "issue", strconv.Itoa(j.Number), []string{j.Author.Handle})
	if err == nil {
		j.AuthorRelation = &rows[0]
	}
}

// relationRows es lo que quien llama puede saber de cada cuenta de names en el proyecto p, que ya puede leer.
func (a *API) relationRows(ctx context.Context, c caller, com *community.Service, p store.Project, kind, key string, names []string) ([]authorRelationJSON, error) {
	ids := make([]uuid.UUID, len(names))
	who := make([]store.User, len(names))
	var known []uuid.UUID
	for i, name := range names {
		names[i] = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(name), "@"))
		if u, err := a.d.Q.GetUserByHandle(ctx, names[i]); err == nil {
			ids[i], who[i] = u.ID, u
			known = append(known, u.ID)
		}
	}
	rel, err := com.RelationsOf(ctx, c.actor, p, kind, key, known)
	if err != nil {
		return nil, err
	}
	out := []authorRelationJSON{}
	for i, name := range names {
		row := authorRelationJSON{User: name}
		if ids[i] != uuid.Nil {
			v := rel.Opened(&ids[i])
			row.Relation, row.Label = string(v), v.Label()
			row.AgentOf = a.agentOf(ctx, c, com, who[i], v)
		}
		out = append(out, row)
	}
	return out, nil
}

// agentOf es quien responde por el agente u, o vacío. De un nombre suelto no se cuenta: hace falta que el agente se vea en
// la página (tiene relación), que aparezca ante cualquiera o que quien pregunta sea su responsable o él mismo. Una
// organización, además, solo si quien pregunta puede verla.
func (a *API) agentOf(ctx context.Context, c caller, com *community.Service, u store.User, rel community.Relation) string {
	if u.Kind != "agent" || u.DisabledAt.Valid {
		return ""
	}
	mine := c.actor.ID != uuid.Nil && (u.ID == c.actor.ID || u.ResponsibleUserID != nil && *u.ResponsibleUserID == c.actor.ID)
	if rel == community.RelNone && !mine && !com.AgentListed(ctx, u.AgentPublic, u.ResponsibleOrgID) {
		return ""
	}
	switch {
	case u.ResponsibleUserID != nil:
		if owner, err := a.d.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
			return owner.Handle
		}
	case u.ResponsibleOrgID != nil:
		if shown, err := com.OrgShown(ctx, c.actor, *u.ResponsibleOrgID); err != nil || !shown {
			return ""
		}
		if o, err := a.d.Q.GetOrg(ctx, *u.ResponsibleOrgID); err == nil {
			return o.Slug
		}
	}
	return ""
}
