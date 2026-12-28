package web

// Qué dejan puesto unas cuentas y sigue ahí cuando se van: webhooks, secretos de tareas y tokens de agentes de la organización.
// Es la misma pieza para la página de un agente desactivado y para las preguntas de quitar a alguien. Nada de esto se apaga:
// se lista para revisarlo, y solo lo que quien mira puede abrir; lo demás ni se cuenta.

import (
	"context"
	"log/slog"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

type leftQuery struct {
	Accounts     []uuid.UUID
	Org, Project *uuid.UUID
	Sending      bool // solo los webhooks que siguen enviando
	Keys         bool // también secretos de tareas y, con Project, los tokens de agentes de la organización que emitieron
}

// leftBehind devuelve, por cada cuenta pedida, lo que dejó ella o un agente del que responde. Si algo no se puede leer no sale.
func (s *Server) leftBehind(ctx context.Context, viewer authz.Actor, q leftQuery) map[uuid.UUID][]vbase.LeftItem {
	out := map[uuid.UUID][]vbase.LeftItem{}
	if len(q.Accounts) == 0 {
		return out
	}
	add := func(by, responsible *uuid.UUID, item vbase.LeftItem) {
		for _, id := range []*uuid.UUID{by, responsible} {
			if id != nil && slices.Contains(q.Accounts, *id) {
				out[*id] = append(out[*id], item)
			}
		}
	}
	failed := func(err error) {
		slog.WarnContext(ctx, "no se pudo leer lo que dejan unas cuentas", "error", err)
	}
	projects := map[uuid.UUID]*store.Project{}
	project := func(id uuid.UUID) *store.Project {
		if p, ok := projects[id]; ok {
			return p
		}
		p, err := s.q.GetProjectByID(ctx, id)
		if err != nil {
			failed(err)
			projects[id] = nil
			return nil
		}
		projects[id] = &p
		return &p
	}
	orgs := map[uuid.UUID]bool{}
	orgSettings := func(id uuid.UUID) bool {
		if ok, done := orgs[id]; done {
			return ok
		}
		orgs[id] = s.authz.Can(ctx, viewer, authz.OrgSettings, authz.OrgRes(id))
		return orgs[id]
	}
	settings := map[uuid.UUID]bool{}
	projectSettings := func(id uuid.UUID) bool {
		if ok, done := settings[id]; done {
			return ok
		}
		p := project(id)
		settings[id] = p != nil && s.authz.Can(ctx, viewer, authz.ProjectSettings, authz.ProjectRes(*p))
		return settings[id]
	}

	hooks, err := s.q.DejadoWebhooks(ctx, store.DejadoWebhooksParams{Accounts: q.Accounts, OrgID: q.Org, ProjectID: q.Project})
	if err != nil {
		failed(err)
	}
	for _, h := range hooks {
		sending := h.Active && !h.PausedAt.Valid
		// Uno de organización que creó o cambió un agente solo envía lo que ese agente ve: desactivado, nada.
		if q.Sending && (!sending || h.ProjectID == nil && h.CreatedBy != nil && slices.Contains(h.AgentAuthors, *h.CreatedBy)) {
			continue
		}
		var item vbase.LeftItem
		where := h.OrgSlug
		if h.ProjectID == nil {
			if !orgSettings(h.OrgID) {
				continue
			}
			item.Href = "/orgs/" + h.OrgSlug + "/webhooks/" + h.ID.String()
		} else {
			if h.ProjectSlug == nil || !projectSettings(*h.ProjectID) {
				continue
			}
			where += "/" + *h.ProjectSlug
			item.Project = "/" + where
			item.Href = item.Project + "/ajustes/webhooks/" + h.ID.String()
		}
		name := h.Name
		if name == "" {
			name = h.UrlHost
		}
		if sending {
			item.Text = textos.CuentasDejadoWebhook.T(ctx, name, where)
		} else {
			item.Text = textos.CuentasDejadoWebhookParado.T(ctx, name, where)
		}
		add(h.CreatedBy, h.ResponsibleUserID, item)
	}
	if !q.Keys {
		return out
	}
	if s.taskSecrets != nil {
		secrets, err := s.q.DejadoSecretos(ctx, store.DejadoSecretosParams{Accounts: q.Accounts, OrgID: q.Org, ProjectID: q.Project})
		if err != nil {
			failed(err)
		}
		for _, x := range secrets {
			p := project(x.ProjectID)
			if p == nil || !s.taskSecrets.CanAdmin(ctx, viewer, *p) {
				continue
			}
			base := "/" + x.OrgSlug + "/" + x.ProjectSlug
			add(x.UpdatedBy, x.ResponsibleUserID, vbase.LeftItem{Href: base + "/tareas/secretos", Project: base,
				Text: textos.CuentasDejadoSecreto.T(ctx, x.Name, x.OrgSlug+"/"+x.ProjectSlug)})
		}
	}
	if q.Org == nil || q.Project == nil {
		return out // al salir de la organización esos tokens se revocan: no queda ninguno
	}
	tokens, err := s.q.DejadoTokens(ctx, store.DejadoTokensParams{OrgID: *q.Org, ProjectID: *q.Project, Accounts: q.Accounts})
	if err != nil {
		failed(err)
	}
	if len(tokens) == 0 {
		return out
	}
	org, err := s.q.GetOrg(ctx, *q.Org)
	if err != nil {
		failed(err)
		return out
	}
	for _, x := range tokens {
		agent := store.User{ID: x.AgentID, Handle: x.AgentHandle, Kind: "agent", ResponsibleOrgID: q.Org}
		if !s.authz.Can(ctx, viewer, authz.AgentManage, authz.AgentRes(agent)) {
			continue
		}
		add(x.CreatedBy, nil, vbase.LeftItem{Href: "/orgs/" + org.Slug + "/agentes/" + x.AgentHandle,
			Text: textos.CuentasDejadoToken.T(ctx, x.Name, x.AgentHandle)})
	}
	return out
}
