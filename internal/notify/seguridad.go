package notify

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/store"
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

// otrasSesiones dice dónde se cierran: el aviso de cambio de correo enlaza a los ajustes de avisos, no a las sesiones.
const otrasSesiones = "Las otras sesiones se cierran en Ajustes, Sesiones."

const securityAdvice = "Si no fuiste tú, cierra las otras sesiones y revisa tus passkeys, tus tokens, tus máquinas conectadas y tus aplicaciones autorizadas."

// SecurityText es el aviso de una línea de la auditoría: título, cuerpo y la pantalla de ajustes donde se resuelve.
func SecurityText(action, resourceID, ip string, detail map[string]any) (title, body, href string) {
	text := func(k string) string { s, _ := detail[k].(string); return s }
	var what []string
	switch action {
	case audit.CredentialRevokedByHolder:
		return heldRevokedText(ip, detail) // credenciales_filtradas.go
	case audit.CredentialExposed:
		return exposedText(detail)
	case audit.LoginNewDevice:
		title, href = "Acceso a tu cuenta desde un dispositivo nuevo", "/ajustes/sesiones"
		what = append(what, "Dispositivo: "+text("dispositivo")+".")
	case audit.RecoveryCodeUsed:
		title, href = "Se usó un código de recuperación de tu cuenta", "/ajustes/dos-pasos"
	case audit.RecoveryCodesRegenerated:
		title, href = "Se generaron códigos de recuperación nuevos en tu cuenta", "/ajustes/dos-pasos"
		what = append(what, "Los anteriores ya no sirven.")
	case audit.PasskeyAdded:
		title, href = "Se añadió una passkey a tu cuenta", "/ajustes/seguridad"
		if resourceID != "" {
			what = append(what, "Nombre: "+resourceID+".")
		}
	case audit.AccountRenamed:
		title, href = "Cambió tu nombre de usuario", "/ajustes/nombre"
		what = append(what, "Antes era @"+text("de")+" y ahora es @"+text("a")+".")
	case audit.PasskeyRemoved:
		title, href = "Se quitó una passkey de tu cuenta", "/ajustes/seguridad"
	case audit.TOTPEnabled:
		title, href = "Se activó el código de dos pasos en tu cuenta", "/ajustes/dos-pasos"
	case audit.TOTPDisabled:
		title, href = "Se quitó el código de dos pasos de tu cuenta", "/ajustes/dos-pasos"
	case audit.TOTPLocked:
		title, href = "Alguien está fallando el segundo paso de tu cuenta", "/ajustes/dos-pasos"
		what = append(what, "Hubo varios códigos incorrectos seguidos. Para llegar ahí hay que haber pasado antes el primer paso o tener abierta una sesión de tu cuenta: "+
			"si no fuiste tú, alguien ya lo tiene, así que protege la cuenta o el correo con el que entras.",
			"La espera para probar otro código de la app crece, hasta el resto del día. Tus códigos de recuperación y tu passkey, si tienes una, siguen sirviendo. Este aviso llega como mucho una vez al día.")
	case audit.IdentityLinked:
		title, href = "Se vinculó una cuenta externa a tu cuenta", "/ajustes/seguridad"
		what = append(what, "Proveedor: "+providerName(resourceID)+".")
	case audit.IdentityUnlinked:
		title, href = "Se desvinculó una forma de entrar de tu cuenta", "/ajustes/seguridad"
		if p := text("proveedor"); p != "" {
			what = append(what, "Proveedor: "+providerName(p)+".")
		}
		if by := text("por"); by != "" {
			what = append(what, "La quitó @"+by+" al borrar la conexión de su organización.")
		}
	case audit.SSOLinked:
		title, href = "Se vinculó el inicio de sesión único de una organización a tu cuenta", "/ajustes/seguridad"
	case audit.LoginRecovery:
		title, href = "Entraron a tu cuenta con un enlace de recuperación", "/ajustes/sesiones"
	case audit.LoginEmailRecovery:
		title, href = "Recuperaron el acceso a tu cuenta con un código por correo", "/ajustes/seguridad"
		what = append(what, "Se añadió una passkey nueva y se cerraron las demás sesiones; tus agentes y tokens siguen activos. Quita las passkeys que ya no tengas, revisa tus tokens y aplicaciones y para lo que no reconozcas en Ajustes, Agentes.")
	case audit.AccountEmailChangeRequested:
		title, href = "Pidieron cambiar la dirección de correo de tu cuenta", "/ajustes/avisos"
		what = append(what, "Dirección nueva: "+text("nueva")+". No cambia hasta que se confirme desde ella; puedes cancelarlo en los ajustes de avisos.", otrasSesiones)
	case audit.AccountEmailChanged:
		title, href = "Cambió la dirección de correo de tu cuenta", "/ajustes/avisos"
		if text("nueva") == "" {
			title = "Se quitó la dirección de correo de avisos de tu cuenta"
		} else {
			what = append(what, "Dirección nueva: "+text("nueva")+".")
		}
		switch text("origen") {
		case originDirectory:
			what = append(what, "La cambió el directorio (SCIM) de la organización "+text("organización")+".")
		case originProvider:
			what = append(what, "Se tomó de la cuenta externa que acabas de vincular.")
		case originAdmin:
			what = append(what, "La cambió @"+text("por")+", que administra la instalación.")
		}
		what = append(what, otrasSesiones)
	case audit.TokenCreated, audit.TokenRotated:
		title, href = "Se creó un token de acceso", "/ajustes/tokens"
		if action == audit.TokenRotated {
			title = "Se rotó un token de acceso"
		}
		if n := text("nombre"); n != "" {
			what = append(what, "Token «"+n+"» de "+text("titular")+".")
		}
	case audit.OAuthGrantCreated:
		title, href = "Autorizaste una aplicación a usar tu cuenta", "/ajustes/aplicaciones"
		if n := text("aplicación"); n != "" {
			what = append(what, "Aplicación: "+n+".")
		}
	case audit.DeviceApproved:
		title, href = "Conectaste una máquina a tu cuenta", "/ajustes/maquinas"
		if n := text("runner"); n != "" {
			title = "Registraste un runner"
			what = append(what, "Runner: "+n+".")
		} else {
			what = append(what, "Actúa como @"+text("como")+".")
		}
		if n := text("máquina"); n != "" {
			what = append(what, "Máquina (según ella): "+n+".")
		}
		if m := text("ip_máquina"); m != "" {
			what = append(what, "La petición salió de "+m+".")
		}
	case audit.DeviceReuse:
		title, href = "Se cerró la sesión de una máquina porque usó un token ya usado", "/ajustes/maquinas"
		if n := text("máquina"); n != "" {
			what = append(what, "Máquina: "+n+".")
		}
		what = append(what, "Puede que alguien copiara sus credenciales. Vuelve a conectarla solo si confías en ella.")
	case audit.AccessCut:
		return accessCutText(detail)
	// Lo decide la organización al exigir SSO: sin IP ni «si no fuiste tú».
	case audit.SSOTokenRequired:
		return "Hay tokens tuyos que necesitan autorización", "La organización " + text("organización") + " exige inicio de sesión único: tus tokens, aplicaciones y sesiones de terminal no valen allí hasta que los autorices.",
			"/orgs/" + text("organización") + "/autorizaciones"
	case audit.ProjectTransferNotice: // a cada dueña de las dos organizaciones, la haya hecho o no
		did := "@" + text("por") + " pasó " + text("de") + " a " + text("a")
		if asked := text("pedido_por"); asked != "" { // traspaso aceptado: lo pidió una y lo aceptó otra
			did = "@" + asked + " pidió pasar " + text("de") + " a " + text("a") + " y @" + text("por") + " lo aceptó"
		}
		return "Un proyecto cambió de organización", did + ". Los accesos que venían de la organización anterior ya no valen.", "/" + text("a")
	case audit.OrgWebhookNotice: // a cada persona dueña menos quien lo hizo; de la dirección, solo la máquina
		title = "Cambió un webhook de una organización tuya"
		end := ". Un webhook de organización recibe los eventos de todos sus proyectos, también de los privados: si no lo esperabas, apágalo y habla con quien lo hizo."
		switch text("cambio") {
		case "creó":
			title = "Se creó un webhook en una organización tuya"
		case "borró":
			title = "Se borró un webhook de una organización tuya"
			end = ". Ese destino deja de recibir los eventos: si no lo esperabas, habla con quien lo hizo."
		}
		if text("limitado") != "" && text("cambio") != "borró" {
			end += " Como lo hizo un agente, solo entrega lo de los proyectos que ese agente puede ver hoy; el límite se quita cuando una persona dueña escribe otra vez el destino."
		}
		if handle := text("responsable"); handle != "" {
			end += " Por ese agente responde @" + handle + "."
		}
		who := "Alguien"
		if handle := text("por"); handle != "" {
			who = "@" + handle
		}
		return title, who + " " + text("cambio") + " un webhook de la organización " + text("organización") + ". Destino: " + text("host_destino") + end,
			"/orgs/" + text("organización") + "/webhooks"
	case audit.OrgWebhookReview: // a las dueñas, cuando quien creó webhooks de la organización deja de serlo o sale
		var hooks []string
		if list, ok := detail["webhooks"].([]any); ok {
			for _, v := range list {
				if item, ok := v.(string); ok {
					hooks = append(hooks, item)
				}
			}
		}
		return "Revisa los webhooks de una organización tuya",
			"@" + text("de") + " dejó de ser dueña o salió de la organización " + text("organización") + ". Los webhooks de organización que creó siguen activos: " +
				strings.Join(hooks, ", ") + ". Si alguno no debe seguir recibiendo los eventos de tus proyectos, apágalo o bórralo.",
			"/orgs/" + text("organización") + "/webhooks"
	case audit.ScimMarkNotice: // a los demás dueños
		return "Se levantó una baja SCIM en tu organización", "@" + text("por") + " levantó la marca de baja de " + text("correo") + " en " + text("organización") +
			". Si no lo esperabas, revisa la auditoría de la organización.", "/orgs/" + text("organización") + "/auditoria"
	// Los dos los hace otra persona: sin su IP ni el consejo de «si no fuiste tú».
	case audit.RecoveryLinkCreated:
		return "Se creó un enlace para entrar en tu cuenta", "Quien administra el servidor creó un enlace de un solo uso, que vale 15 minutos y abre tu cuenta. " +
			"Si no lo pediste, habla con quien administra la instalación y revisa tus sesiones.", "/ajustes/sesiones"
	case audit.InstanceAdminGranted:
		return "Ahora administras esta instalación", "Si no lo esperabas, revísalo con quien administra la instalación.", "/ajustes/seguridad"
	case audit.UserDisabled:
		return "Se desactivó tu cuenta", "No puedes entrar hasta que se reactive. Para saber el motivo, escribe a quien administra esta instalación.", "/ajustes/seguridad"
	default:
		return "", "", ""
	}
	if ip != "" {
		what = append(what, "Desde la IP "+ip+".")
	}
	return title, strings.Join(what, " ") + "\n" + securityAdvice, href
}

// accessCutText es el aviso de haber salido de una organización. No lleva el consejo de «si no fuiste tú» ni IP: casi siempre
// lo decide otra persona.
func accessCutText(detail map[string]any) (title, body, href string) {
	// El asunto no nombra la organización y el cuerpo da su nombre corto, no el que escribe quien la administra: puede ser
	// cualquier frase, y esto sale por correo como aviso de seguridad.
	org, _ := detail["organización"].(string)
	title = "Perdiste el acceso a una organización"
	if own, _ := detail["propia"].(bool); own {
		title = "Saliste de una organización"
	}
	what := []string{"Organización: " + org + ". Ya no tienes en ella rol, equipo ni credencial; lo público lo sigues viendo como cualquiera. " +
		"Lo que tienes en otras organizaciones sigue como estaba."}
	if ext, _ := detail["externo"].(bool); ext {
		title = "Ahora eres colaborador externo de una organización"
		what = []string{"Organización: " + org + ". Ya no eres miembro: conservas el acceso que tenías a sus proyectos, pero se cortaron tus credenciales de ella."}
	}
	for _, l := range []struct{ key, label string }{{"tokens_revocados", "Tokens revocados"}, {"tokens_recortados", "Tokens que siguen sin sus proyectos"}} {
		list, _ := detail[l.key].([]any)
		var names []string
		for i, n := range list {
			if i == 10 {
				names = append(names, "y "+strconv.Itoa(len(list)-i)+" más")
				break
			}
			s, _ := n.(string)
			names = append(names, "«"+s+"»")
		}
		if len(names) > 0 {
			what = append(what, l.label+": "+strings.Join(names, ", ")+".")
		}
	}
	for _, l := range []struct{ key, label string }{{"autorizaciones_revocadas", "Autorizaciones de aplicaciones y máquinas revocadas"},
		{"autorizaciones_recortadas", "Autorizaciones que siguen sin esa organización"}, {"runners_revocados", "Runners revocados"}, {"scim_revocados", "Tokens SCIM revocados"}} {
		if n, _ := detail[l.key].(float64); n > 0 {
			what = append(what, l.label+": "+strconv.Itoa(int(n))+".")
		}
	}
	return title, strings.Join(what, " "), "/ajustes/tokens"
}

func providerName(p string) string {
	switch {
	case p == "github":
		return "GitHub"
	case p == "google":
		return "Google"
	case strings.HasPrefix(p, "sso:"):
		return "el SSO de una organización"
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
		title, body, href := SecurityText(r.Action, r.ResourceID, r.Ip, detail)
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
