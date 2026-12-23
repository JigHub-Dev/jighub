package mcpsrv

// La auditoría de una organización o de la instalación entera: buscar y filtrar. Lo decide /api/v1.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type auditLogInput struct {
	Streams      bool   `json:"streams,omitempty" jsonschema:"true: en vez de los hechos, cómo va el envío de la auditoría a sus destinos (pendientes, retraso, descartados)"`
	Org          string `json:"org" jsonschema:"organización"`
	Q            string `json:"q,omitempty" jsonschema:"texto a buscar en el recurso y el detalle"`
	Action       string `json:"action,omitempty" jsonschema:"acción, por ejemplo org.member.added"`
	Actor        string `json:"actor,omitempty" jsonschema:"cuenta que lo hizo"`
	Result       string `json:"result,omitempty" jsonschema:"ok, denied o error"`
	ResourceKind string `json:"resource_kind,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	From         string `json:"from,omitempty" jsonschema:"AAAA-MM-DD; sin él, los últimos 30 días"`
	Until        string `json:"until,omitempty" jsonschema:"AAAA-MM-DD, incluido"`
	Cursor       string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Limit        int    `json:"limit,omitempty" jsonschema:"hechos por página, hasta 100"`
}

type instanceAuditLogInput struct {
	Q            string `json:"q,omitempty" jsonschema:"texto a buscar en el recurso y el detalle"`
	Action       string `json:"action,omitempty" jsonschema:"acción, por ejemplo auth.login.failed"`
	Actor        string `json:"actor,omitempty" jsonschema:"cuenta que lo hizo"`
	Result       string `json:"result,omitempty" jsonschema:"ok, denied o error"`
	ResourceKind string `json:"resource_kind,omitempty"`
	ResourceID   string `json:"resource_id,omitempty"`
	From         string `json:"from,omitempty" jsonschema:"AAAA-MM-DD; sin él, los últimos 30 días"`
	Until        string `json:"until,omitempty" jsonschema:"AAAA-MM-DD, incluido"`
	Cursor       string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	Limit        int    `json:"limit,omitempty" jsonschema:"hechos por página, hasta 100"`
}

func registerAuditLog(srv *mcp.Server, s *session) {
	add(srv, "instance_audit_log", "Auditoría de la instalación", "Auditoría de toda la instalación. Solo quien la administra, con token sin recortar y org.audit.read.", true, s.instanceAuditLog)
	add(srv, "audit_log", "Auditoría de la organización", "Lo que pasó en una organización: quién, qué, sobre qué, desde dónde y con qué resultado, lo más nuevo primero. Solo dueños; el token necesita org.audit.read marcado.", true, s.auditLog)
}

func (s *session) auditLog(ctx context.Context, in auditLogInput) (string, error) {
	if in.Org == "" || in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	if in.Streams {
		return s.auditStreams(ctx, in) // organizacion_accesos_y_envios.go
	}
	return s.auditPageOf(ctx, "/api/v1/orgs/"+url.PathEscape(in.Org)+"/audit-log", instanceAuditLogInput{Q: in.Q, Action: in.Action, Actor: in.Actor,
		Result: in.Result, ResourceKind: in.ResourceKind, ResourceID: in.ResourceID, From: in.From, Until: in.Until, Cursor: in.Cursor, Limit: in.Limit})
}

func (s *session) instanceAuditLog(ctx context.Context, in instanceAuditLogInput) (string, error) {
	return s.auditPageOf(ctx, "/api/v1/instance/audit-log", in)
}

// auditPageOf pide una página de auditoría a la ruta y la devuelve como la manda la API.
func (s *session) auditPageOf(ctx context.Context, path string, in instanceAuditLogInput) (string, error) {
	q := url.Values{}
	for k, v := range map[string]string{"q": in.Q, "action": in.Action, "actor": strings.TrimPrefix(in.Actor, "@"), "result": in.Result,
		"resource_kind": in.ResourceKind, "resource_id": in.ResourceID, "from": in.From, "until": in.Until, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if in.Limit > 0 {
		q.Set("limit", strconv.Itoa(in.Limit))
	}
	data, _, size, err := s.download(ctx, path+"?"+q.Encode(), accessCSVMax)
	if err != nil {
		return "", err
	}
	if size > accessCSVMax {
		return "", errTooLong("la página", accessCSVMax, "pide menos con limit")
	}
	return string(data), nil
}
