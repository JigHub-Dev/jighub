package notify

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Avisos de seguridad de la cuenta (docs/CUENTAS-Y-PERMISOS.md, «Avisos de seguridad»). Salen de la auditoría: cada hecho
// de la lista ya se escribe en audit_events dentro de la transacción que lo causa, así que aquí solo se lee lo que falta
// por avisar. La petición que lo causó no espera al correo ni puede fallar por él.

// KindSecurity es un hecho de seguridad de la cuenta de una persona. No es de ningún proyecto y no se puede apagar.
const KindSecurity Kind = "seguridad"

var securityActions = []string{
	audit.LoginNewDevice, audit.RecoveryCodeUsed, audit.RecoveryCodesRegenerated, audit.PasskeyAdded, audit.PasskeyRemoved, audit.TOTPEnabled,
	audit.TOTPDisabled, audit.TOTPLocked, audit.IdentityLinked, audit.IdentityUnlinked, audit.SSOLinked, audit.LoginRecovery, audit.TokenCreated,
	audit.TokenRotated, audit.OAuthGrantCreated, audit.AccountEmailChangeRequested, audit.AccountEmailChanged, audit.LoginEmailRecovery,
	audit.DeviceApproved, audit.DeviceReuse, audit.AccessCut, audit.InstanceAdminGranted, audit.UserDisabled, audit.ProjectTransferNotice,
	audit.SSOTokenRequired, audit.AccountRenamed, audit.OrgWebhookNotice, audit.OrgWebhookReview, audit.ScimMarkNotice,
	audit.RecoveryLinkCreated, audit.CredentialRevokedByHolder, audit.CredentialExposed,
}

// Quién cambió la dirección, cuando no fue la propia persona desde sus ajustes (detalle «origen» de la auditoría).
const (
	originDirectory = "directorio"
	originProvider  = "proveedor"
	originAdmin     = "administrador"
)

// Lo que la auditoría anota como cambio de un webhook (webhooks.noticeOrg) y cómo se lee.
var webhookChanges = map[string]idioma.Texto{
	"creó":                         textos.EnjambreAccesoSegCambioCreo,            // idioma: no
	"cambió":                       textos.EnjambreAccesoSegCambioCambio,          // idioma: no
	"borró":                        textos.EnjambreAccesoSegCambioBorro,           // idioma: no
	"rotó el secreto de":           textos.EnjambreAccesoSegCambioRoto,            // idioma: no
	"apagó":                        textos.EnjambreAccesoSegCambioApago,           // idioma: no
	"encendió":                     textos.EnjambreAccesoSegCambioEncendio,        // idioma: no
	"reenvió una entrega de":       textos.EnjambreAccesoSegCambioReenvio,         // idioma: no
	"reenvió entregas fallidas de": textos.EnjambreAccesoSegCambioReenvioFallidas, // idioma: no
}

// SecurityText es el aviso de una línea de la auditoría: título, cuerpo y la pantalla de ajustes donde se resuelve.
func SecurityText(ctx context.Context, action, resourceID, ip string, detail map[string]any) (title, body, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	var what []string
	switch action {
	case audit.CredentialRevokedByHolder:
		return heldRevokedText(ctx, ip, detail) // credenciales_filtradas.go
	case audit.CredentialExposed:
		return exposedText(ctx, detail)
	case audit.LoginNewDevice:
		title, href = textos.EnjambreAccesoSegDispositivoNuevo.T(ctx), "/ajustes/sesiones"
		what = append(what, textos.EnjambreAccesoSegDispositivo.T(ctx, text("dispositivo")))
	case audit.RecoveryCodeUsed:
		title, href = textos.EnjambreAccesoSegCodigoUsado.T(ctx), "/ajustes/dos-pasos"
	case audit.RecoveryCodesRegenerated:
		title, href = textos.EnjambreAccesoSegCodigosNuevos.T(ctx), "/ajustes/dos-pasos"
		what = append(what, textos.EnjambreAccesoSegCodigosAnteriores.T(ctx))
	case audit.PasskeyAdded:
		title, href = textos.EnjambreAccesoSegPasskeyNueva.T(ctx), "/ajustes/seguridad"
		if resourceID != "" {
			what = append(what, textos.EnjambreAccesoSegNombre.T(ctx, resourceID))
		}
	case audit.AccountRenamed:
		title, href = textos.EnjambreAccesoSegUsuarioCambio.T(ctx), "/ajustes/nombre"
		what = append(what, textos.EnjambreAccesoSegUsuarioAntes.T(ctx, text("de"), text("a")))
	case audit.PasskeyRemoved:
		title, href = textos.EnjambreAccesoSegPasskeyQuitada.T(ctx), "/ajustes/seguridad"
	case audit.TOTPEnabled:
		title, href = textos.EnjambreAccesoSegDosPasosActivado.T(ctx), "/ajustes/dos-pasos"
	case audit.TOTPDisabled:
		title, href = textos.EnjambreAccesoSegDosPasosQuitado.T(ctx), "/ajustes/dos-pasos"
	case audit.TOTPLocked:
		title, href = textos.EnjambreAccesoSegSegundoPasoFallando.T(ctx), "/ajustes/dos-pasos"
		what = append(what, textos.EnjambreAccesoSegCodigosIncorrectos.T(ctx),
			textos.EnjambreAccesoSegEsperaCodigo.T(ctx))
	case audit.IdentityLinked:
		title, href = textos.EnjambreAccesoSegCuentaVinculada.T(ctx), "/ajustes/seguridad"
		what = append(what, textos.EnjambreAccesoSegProveedor.T(ctx, providerName(ctx, resourceID)))
	case audit.IdentityUnlinked:
		title, href = textos.EnjambreAccesoSegFormaDesvinculada.T(ctx), "/ajustes/seguridad"
		if p := text("proveedor"); p != "" {
			what = append(what, textos.EnjambreAccesoSegProveedor.T(ctx, providerName(ctx, p)))
		}
		if by := text("por"); by != "" {
			what = append(what, textos.EnjambreAccesoSegLaQuito.T(ctx, by))
		}
	case audit.SSOLinked:
		title, href = textos.EnjambreAccesoSegSSOVinculado.T(ctx), "/ajustes/seguridad"
	case audit.LoginRecovery:
		title, href = textos.EnjambreAccesoSegEntraronEnlace.T(ctx), "/ajustes/sesiones"
	case audit.LoginEmailRecovery:
		title, href = textos.EnjambreAccesoSegRecuperaronCorreo.T(ctx), "/ajustes/seguridad"
		what = append(what, textos.EnjambreAccesoSegPasskeyYSesiones.T(ctx))
	case audit.AccountEmailChangeRequested:
		title, href = textos.EnjambreAccesoSegPidieronCorreo.T(ctx), "/ajustes/avisos"
		what = append(what, textos.EnjambreAccesoSegDireccionPendiente.T(ctx, text("nueva")), textos.EnjambreAccesoSegOtrasSesiones.T(ctx))
	case audit.AccountEmailChanged:
		title, href = textos.EnjambreAccesoSegCorreoCambio.T(ctx), "/ajustes/avisos"
		if text("nueva") == "" {
			title = textos.EnjambreAccesoSegCorreoQuitado.T(ctx)
		} else {
			what = append(what, textos.EnjambreAccesoSegDireccionNueva.T(ctx, text("nueva")))
		}
		switch text("origen") {
		case originDirectory:
			what = append(what, textos.EnjambreAccesoSegCambioDirectorio.T(ctx, text("organización"))) // idioma: no
		case originProvider:
			what = append(what, textos.EnjambreAccesoSegCambioProveedor.T(ctx))
		case originAdmin:
			what = append(what, textos.EnjambreAccesoSegCambioAdmin.T(ctx, text("por")))
		}
		what = append(what, textos.EnjambreAccesoSegOtrasSesiones.T(ctx))
	case audit.TokenCreated, audit.TokenRotated:
		title, href = textos.EnjambreAccesoSegTokenCreado.T(ctx), "/ajustes/tokens"
		if action == audit.TokenRotated {
			title = textos.EnjambreAccesoSegTokenRotado.T(ctx)
		}
		if n := text("nombre"); n != "" {
			what = append(what, textos.EnjambreAccesoSegTokenDe.T(ctx, n, text("titular")))
		}
	case audit.OAuthGrantCreated:
		title, href = textos.EnjambreAccesoSegAplicacionAutorizada.T(ctx), "/ajustes/aplicaciones"
		if n := text("aplicación"); n != "" { // idioma: no
			what = append(what, textos.EnjambreAccesoSegAplicacion.T(ctx, n))
		}
	case audit.DeviceApproved:
		title, href = textos.EnjambreAccesoSegMaquinaConectada.T(ctx), "/ajustes/maquinas"
		if n := text("runner"); n != "" {
			title = textos.EnjambreAccesoSegRunnerRegistrado.T(ctx)
			what = append(what, textos.EnjambreAccesoSegRunner.T(ctx, n))
		} else {
			what = append(what, textos.EnjambreAccesoSegActuaComo.T(ctx, text("como")))
		}
		if n := text("máquina"); n != "" { // idioma: no
			what = append(what, textos.EnjambreAccesoSegMaquinaSegunElla.T(ctx, n))
		}
		if m := text("ip_máquina"); m != "" { // idioma: no
			what = append(what, textos.EnjambreAccesoSegPeticionDesde.T(ctx, m))
		}
	case audit.DeviceReuse:
		title, href = textos.EnjambreAccesoSegTokenUsado.T(ctx), "/ajustes/maquinas"
		if n := text("máquina"); n != "" { // idioma: no
			what = append(what, textos.EnjambreAccesoSegMaquina.T(ctx, n))
		}
		what = append(what, textos.EnjambreAccesoSegCredencialesCopiadas.T(ctx))
	case audit.AccessCut:
		return accessCutText(ctx, detail)
	// Lo decide la organización al exigir SSO: sin IP ni «si no fuiste tú».
	case audit.SSOTokenRequired:
		org := text("organización") // idioma: no
		return textos.EnjambreAccesoSegTokensSinAutorizar.T(ctx), textos.EnjambreAccesoSegExigeSSO.T(ctx, org), "/orgs/" + org + "/autorizaciones"
	case audit.ProjectTransferNotice: // a cada dueña de las dos organizaciones, la haya hecho o no
		did := textos.EnjambreAccesoSegPaso.T(ctx, text("por"), text("de"), text("a"))
		if asked := text("pedido_por"); asked != "" { // traspaso aceptado: lo pidió una y lo aceptó otra
			did = textos.EnjambreAccesoSegPidioPasar.T(ctx, asked, text("de"), text("a")) + textos.EnjambreAccesoSegLoAcepto.T(ctx, text("por"))
		}
		return textos.EnjambreAccesoSegCambioOrg.T(ctx), did + textos.EnjambreAccesoSegAccesosAnteriores.T(ctx), "/" + text("a")
	case audit.OrgWebhookNotice: // a cada persona dueña menos quien lo hizo; de la dirección, solo la máquina
		title = textos.EnjambreAccesoSegWebhookCambiado.T(ctx)
		end := textos.EnjambreAccesoSegWebhookRecibeTodo.T(ctx)
		switch text("cambio") {
		case "creó": // idioma: no
			title = textos.EnjambreAccesoSegWebhookCreado.T(ctx)
		case "borró": // idioma: no
			title = textos.EnjambreAccesoSegWebhookBorrado.T(ctx)
			end = textos.EnjambreAccesoSegWebhookDejaDeRecibir.T(ctx)
		}
		if text("limitado") != "" && text("cambio") != "borró" { // idioma: no
			end += textos.EnjambreAccesoSegWebhookLimitado.T(ctx)
		}
		if handle := text("responsable"); handle != "" {
			end += textos.EnjambreAccesoSegWebhookResponsable.T(ctx, handle)
		}
		who := textos.EnjambreAccesoSegAlguien.T(ctx)
		if handle := text("por"); handle != "" {
			who = "@" + handle
		}
		change, org := text("cambio"), text("organización") // idioma: no
		if t, ok := webhookChanges[change]; ok {
			change = t.T(ctx)
		}
		return title, textos.EnjambreAccesoSegWebhookQuien.T(ctx, who, change, org) + textos.EnjambreAccesoSegWebhookDestino.T(ctx, text("host_destino")) + end,
			"/orgs/" + org + "/webhooks"
	case audit.OrgWebhookReview: // a las dueñas, cuando quien creó webhooks de la organización deja de serlo o sale
		var hooks []string
		if list, ok := detail["webhooks"].([]any); ok {
			for _, v := range list {
				if item, ok := v.(string); ok {
					hooks = append(hooks, item)
				}
			}
		}
		org := text("organización") // idioma: no
		return textos.EnjambreAccesoSegRevisaWebhooks.T(ctx),
			textos.EnjambreAccesoSegWebhooksActivos.T(ctx, text("de"), org, strings.Join(hooks, ", ")),
			"/orgs/" + org + "/webhooks"
	case audit.ScimMarkNotice: // a los demás dueños
		org := text("organización") // idioma: no
		return textos.EnjambreAccesoSegBajaSCIM.T(ctx), textos.EnjambreAccesoSegLevantoBaja.T(ctx, text("por"), text("correo"), org), "/orgs/" + org + "/auditoria"
	// Los dos los hace otra persona: sin su IP ni el consejo de «si no fuiste tú».
	case audit.RecoveryLinkCreated:
		return textos.EnjambreAccesoSegEnlaceCreado.T(ctx), textos.EnjambreAccesoSegEnlaceDeUnUso.T(ctx), "/ajustes/sesiones"
	case audit.InstanceAdminGranted:
		return textos.EnjambreAccesoSegAhoraAdministras.T(ctx), textos.EnjambreAccesoSegRevisaConAdmin.T(ctx), "/ajustes/seguridad"
	case audit.UserDisabled:
		return textos.EnjambreAccesoSegCuentaDesactivada.T(ctx), textos.EnjambreAccesoSegNoPuedesEntrar.T(ctx), "/ajustes/seguridad"
	default:
		return "", "", ""
	}
	if ip != "" {
		what = append(what, textos.EnjambreAccesoSegDesdeIP.T(ctx, ip))
	}
	return title, strings.Join(what, " ") + "\n" + textos.EnjambreAccesoSegConsejo.T(ctx), href
}

// accessCutText es el aviso de haber salido de una organización. No lleva el consejo de «si no fuiste tú» ni IP: casi siempre
// lo decide otra persona.
func accessCutText(ctx context.Context, detail map[string]any) (title, body, href string) {
	// El asunto no nombra la organización y el cuerpo da su nombre corto, no el que escribe quien la administra: puede ser
	// cualquier frase, y esto sale por correo como aviso de seguridad.
	org, _ := detail["organización"].(string) // idioma: no
	title = textos.EnjambreAccesoSegPerdisteAcceso.T(ctx)
	if own, _ := detail["propia"].(bool); own {
		title = textos.EnjambreAccesoSegSaliste.T(ctx)
	}
	what := []string{textos.EnjambreAccesoSegFueraDeOrg.T(ctx, org)}
	if ext, _ := detail["externo"].(bool); ext {
		title = textos.EnjambreAccesoSegAhoraExterno.T(ctx)
		what = []string{textos.EnjambreAccesoSegYaNoMiembro.T(ctx, org)}
	}
	type row struct {
		key   string
		label idioma.Texto
	}
	for _, l := range []row{{"tokens_revocados", textos.EnjambreAccesoSegTokensRevocados}, {"tokens_recortados", textos.EnjambreAccesoSegTokensRecortados}} {
		list, _ := detail[l.key].([]any)
		var names []string
		for i, n := range list {
			if i == 10 {
				names = append(names, textos.EnjambreAccesoSegYMas.T(ctx, idioma.Numero(ctx, len(list)-i)))
				break
			}
			s, _ := n.(string)
			names = append(names, textos.EnjambreAccesoSegEntreComillas.T(ctx, s))
		}
		if len(names) > 0 {
			what = append(what, l.label.T(ctx)+": "+strings.Join(names, ", ")+".")
		}
	}
	for _, l := range []row{{"autorizaciones_revocadas", textos.EnjambreAccesoSegAutorizacionesRevocadas},
		{"autorizaciones_recortadas", textos.EnjambreAccesoSegAutorizacionesRecortadas}, {"runners_revocados", textos.EnjambreAccesoSegRunnersRevocados}, {"scim_revocados", textos.EnjambreAccesoSegScimRevocados}} {
		if n, _ := detail[l.key].(float64); n > 0 {
			what = append(what, l.label.T(ctx)+": "+idioma.Numero(ctx, int(n))+".")
		}
	}
	return title, strings.Join(what, " "), "/ajustes/tokens"
}

func providerName(ctx context.Context, p string) string {
	switch {
	case p == "github":
		return "GitHub"
	case p == "google":
		return "Google"
	case strings.HasPrefix(p, "sso:"):
		return textos.EnjambreAccesoSegSSODeOrg.T(ctx)
	}
	return p
}

// PublishSecurity avisa de los hechos de seguridad que aún no se avisaron y devuelve cuántos fueron. Es idempotente: cada
// línea de la auditoría tiene su propia clave de evento. Lee la auditoría de todas las organizaciones: va en mantenimiento.
func (h *Hub) PublishSecurity(ctx context.Context) (int, error) {
	rows, err := h.q.ListPendingSecurityNotices(ctx, store.ListPendingSecurityNoticesParams{Actions: securityActions, MaxRows: 200})
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, r := range rows {
		var detail map[string]any
		_ = json.Unmarshal(r.Detail, &detail)
		// El aviso se guarda ya escrito, así que va en el idioma de quien lo recibe.
		u, err := h.q.GetUser(ctx, r.UserID)
		if err != nil {
			return sent, err
		}
		title, body, href := SecurityText(idioma.Con(ctx, u.Language), r.Action, r.ResourceID, r.Ip, detail)
		if title == "" {
			continue
		}
		subject := ""
		if r.Action == audit.AccountEmailChangeRequested || r.Action == audit.AccountEmailChanged {
			subject = subjectEmail
		}
		fresh, err := h.Publish(ctx, Event{Kind: KindSecurity, Targets: []uuid.UUID{r.UserID}, Title: title, Body: strings.TrimSpace(body), Href: href,
			// «at» es cuándo pasó: decide a qué dirección sale el correo (ListPendingSecurityEmail).
			Subject: subject, Data: map[string]any{"at": r.At.Time}, Key: "seguridad:" + strconv.FormatInt(r.ID, 10)})
		if err != nil {
			return sent, err
		}
		if fresh {
			sent++
		}
	}
	// Y los cambios sensibles de una organización, a sus dueños (organizacion.go).
	org, err := h.publishOrgChanges(ctx)
	return sent + org, err
}
