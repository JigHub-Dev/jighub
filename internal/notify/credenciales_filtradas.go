package notify

// Avisos de secretos de jighub a la vista (internal/tokens/filtrado.go).

import (
	"context"
	"strings"

	"jighub/internal/textos"
)

// credencialDe nombra una credencial según la clase que anota la auditoría (tokens.Cred*) y dice dónde se crea otra.
func credencialDe(ctx context.Context, detail map[string]any) (what, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	switch text("clase") {
	case "autorizacion":
		what, href = textos.EnjambreAgentesCredAutorizacion.T(ctx), "/ajustes/sesiones"
	case "scim":
		what, href = textos.EnjambreAgentesCredScim.T(ctx), "/avisos"
	case "secreto_de_aplicacion":
		what, href = textos.EnjambreAgentesCredSecretoApp.T(ctx), "/ajustes/aplicaciones"
	case "enlace":
		what, href = textos.EnjambreAgentesCredEnlace.T(ctx), "/avisos"
	default:
		what, href = textos.EnjambreAgentesCredToken.T(ctx), "/ajustes/tokens"
	}
	if name := strings.TrimSpace(text("nombre")); name != "" && text("clase") != "enlace" {
		what = textos.EnjambreAgentesCredNombre.T(ctx, what, name)
	}
	if holder := text("titular"); holder != "" {
		what = textos.EnjambreAgentesCredTitular.T(ctx, what, holder)
	}
	return what, href
}

func exposedText(ctx context.Context, detail map[string]any) (title, body, href string) {
	what, _ := credencialDe(ctx, detail)
	body = textos.EnjambreAgentesSecretoVale.T(ctx, what)
	if where, _ := detail["donde"].(string); where != "" {
		body = textos.EnjambreAgentesSecretoDonde.T(ctx, body, where)
	}
	return textos.EnjambreAgentesSecretoALaVista.T(ctx), strings.ToUpper(body[:1]) + body[1:] + ". " + textos.EnjambreAgentesSecretoAnula.T(ctx), "/ajustes/hallados"
}

func heldRevokedText(ctx context.Context, ip string, detail map[string]any) (title, body, href string) {
	what, href := credencialDe(ctx, detail)
	body = textos.EnjambreAgentesSecretoPresentado.T(ctx, what)
	if ip != "" {
		body += " " + textos.EnjambreAgentesSecretoDesde.T(ctx, ip)
	}
	return textos.EnjambreAgentesSecretoAnulado.T(ctx), body + " " + textos.EnjambreAgentesSecretoNuevo.T(ctx), href
}
