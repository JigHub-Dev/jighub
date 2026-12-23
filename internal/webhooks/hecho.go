package webhooks

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Fact implementa hechos.Salida: publicar, archivar, renombrar, derivar, el sitio y los tableros, desde donde se hagan (web,
// API, MCP o `jh`). La actividad la apunta internal/hechos; aquí solo salen las entregas. p puede traer solo parte.
func (b Bridge) Fact(ctx context.Context, p store.Project, kind, actor string, data map[string]any) {
	ctx, cancel := detached(ctx)
	defer cancel()
	org, full, ok := b.project(ctx, p.ID)
	if !ok {
		slog.Debug("webhooks: sin proyecto para el hecho", "tipo", kind)
		return
	}
	data["url"] = b.S.ProjectURL(org, full, "")
	if kind == ProjectVisibility && data["to"] == authz.VisPublic {
		b.published(ctx, full, actor, data)
	}
	switch kind {
	case ProjectDerived:
		b.derived(ctx, org, full, actor, data)
		return
	case WikiCreated, WikiEdited, WikiDeleted, WikiRestored:
		path := "/wiki"
		if slug, _ := data["slug"].(string); slug != "" {
			path += "/" + slug
		}
		data["url"] = b.S.ProjectURL(org, full, path)
	}
	if kind == IncidentNoteAdded || kind == IncidentNoteDeleted {
		data["url"] = b.S.ProjectURL(org, full, fmt.Sprintf("/incidentes/%v", data["id"]))
		if trunk, _ := data["trunk"].(string); trunk != "" {
			data["url"] = b.S.ProjectURL(org, full, fmt.Sprintf("/troncos?tronco=%s#incidente-%v", url.QueryEscape(trunk), data["id"]))
		}
	}
	if kind == BoardPublished || kind == BoardUnpublished {
		data["url"] = fmt.Sprintf("%s/%s/tableros/%v", b.S.baseURL, org.Slug, data["number"])
	}
	b.S.Emit(ctx, Event{Org: org, Project: full, Type: kind, Actor: actor, Data: data})
}

// published avisa al original cuando un derivado suyo pasa a público. data es la del cambio de visibilidad.
func (b Bridge) published(ctx context.Context, made store.Project, actor string, data map[string]any) {
	if made.OriginProjectID == nil || *made.OriginProjectID == made.ID {
		return
	}
	org, origin, ok := b.project(rls.Maintenance(ctx, "derivados: el original de una copia que se publica"), *made.OriginProjectID)
	if !ok {
		return
	}
	out := map[string]any{"url": b.S.ProjectURL(org, origin, ""), "copy": made.ID, "copy_org": made.OrgID}
	for _, k := range []string{"agent", "responsible"} {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	b.derived(rls.WithOrg(ctx, origin.OrgID), org, origin, actor, out)
}

// derived avisa al original de que lo derivaron. Quien administra su webhook puede no ver la copia: de una privada o interna no
// sale nada (ni nombre, ni quién, ni recuento). Se avisa una sola vez por copia.
func (b Bridge) derived(ctx context.Context, org store.Organization, origin store.Project, actor string, data map[string]any) {
	id, _ := data["copy"].(uuid.UUID)
	copyOrg, _ := data["copy_org"].(uuid.UUID)
	there := rls.WithOrg(ctx, copyOrg)
	o, p, ok := b.project(there, id) // se lee de nuevo: registrar el origen pudo bajarle la visibilidad
	if !ok || p.Visibility != authz.VisPublic || !authz.New(b.S.q).Can(there, authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(p)) {
		return
	}
	claim, can := b.S.q.(interface {
		ClaimDerivedNotice(context.Context, uuid.UUID) (int64, error)
	})
	if !can {
		return
	}
	if n, err := claim.ClaimDerivedNotice(there, p.ID); err != nil || n == 0 {
		if err != nil {
			slog.WarnContext(ctx, "webhooks: no se pudo apuntar el aviso de derivado", "proyecto", p.Slug, "error", err)
		}
		return
	}
	out := map[string]any{"url": data["url"], "derived_project": o.Slug + "/" + p.Slug, "derived_url": b.S.ProjectURL(o, p, "")}
	for _, k := range []string{"agent", "responsible"} {
		if v, ok := data[k]; ok {
			out[k] = v
		}
	}
	b.S.Emit(ctx, Event{Org: org, Project: origin, Type: ProjectDerived, Actor: actor, Data: out})
}
