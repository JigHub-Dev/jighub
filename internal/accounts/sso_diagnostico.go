package accounts

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// Diagnóstico de las entradas SSO rechazadas: la auditoría (sso.login.failed) ya guarda la etapa y el motivo; aquí se leen y
// se les añade qué revisar. Solo las de la propia organización.

// ssoFailuresOnPage son las que se enseñan.
const ssoFailuresOnPage = 10

// SSOFailure es una entrada que no pasó.
type SSOFailure struct {
	At     time.Time
	IP     string
	Stage  string // etapa de la auditoría
	Reason string
}

// Where dice en qué paso se quedó.
func (f SSOFailure) Where() string {
	switch f.Stage {
	case "descubrimiento":
		return "Al buscar el proveedor"
	case "petición":
		return "Al preparar la petición"
	case "proveedor":
		return "El proveedor no la autorizó"
	case "secreto", "claves":
		return "Al abrir las claves de la conexión"
	case "id_token":
		return "Al comprobar el id_token"
	case "respuesta", "replay", "relay", "formulario":
		return "Al comprobar la respuesta del proveedor"
	case "state", "código", "ceremonia", "cuenta", "confirmación":
		return "En el navegador de la persona"
	case "prueba":
		return "En la entrada de prueba"
	case "inactiva":
		return "La conexión no estaba activa"
	}
	return "Al aplicar las reglas de la conexión"
}

// Hint dice qué revisar; vacío si el motivo ya lo dice todo.
func (f SSOFailure) Hint() string {
	r := strings.ToLower(f.Reason)
	has := func(words ...string) bool {
		for _, w := range words {
			if strings.Contains(r, w) {
				return true
			}
		}
		return false
	}
	switch {
	case has("invalid_client", "unauthorized_client"):
		return "El client ID o el secreto no son los de la aplicación en tu proveedor, o el secreto caducó."
	case has("redirect_uri"):
		return "Registra en tu proveedor la dirección de retorno exacta que aparece arriba."
	case has("access_denied"):
		return "La persona no está asignada a la aplicación en tu proveedor, o canceló."
	case has("invalid_scope"):
		return "Permite en tu proveedor los permisos openid, email y profile."
	case has("destination", "recipient"):
		return "La dirección ACS (retorno) en tu proveedor tiene que ser exactamente la de arriba."
	case has("audiencia"):
		return "En tu proveedor, la audiencia tiene que ser el entityID de jighub que aparece arriba."
	case has("descifrar"):
		return "Tu proveedor cifra con un certificado del SP que no es el actual: carga el de arriba."
	case has("certificado", "firma", "firmad", "signature"):
		return "Comprueba el certificado de firma guardado: si el proveedor lo cambió, pega el nuevo o vuelve a leer sus metadatos."
	case has("reloj", "venció", "todavía no es válida", "fechada en el futuro", "expired"):
		return "Revisa la hora del servidor del proveedor y que la persona no tarde demasiado en la pantalla de entrada."
	case has("nameid"):
		return "Configura en tu proveedor el NameID como persistente o como correo."
	case has("entityid configurado", "issuer"):
		return "El emisor que manda tu proveedor no es el de la conexión."
	case has("no envió tu correo"):
		return "Haz que el proveedor mande el correo: permiso email en OIDC, atributo de correo en SAML."
	case has("no está verificado"):
		return "Marca el correo de la persona como verificado en tu proveedor."
	case has("dominio verificado"):
		return "El dominio de ese correo tiene que estar verificado aquí y admitido en la conexión."
	case has("alta automática está apagada"):
		return "Invita a la persona, dala de alta por SCIM o enciende el alta al primer acceso."
	case has("ya existe una cuenta"):
		return "La persona tiene que entrar como siempre y abrir «Entrar con SSO» para vincular su cuenta."
	case has("relaystate", "(state)", "inresponseto") || f.Stage == "ceremonia":
		return "La entrada caducó o se abrió en otro navegador: que la persona empiece de nuevo."
	case has("cambió la clave maestra"):
		return "Quien administra la instalación cambió la clave maestra: guarda de nuevo el secreto o prepara un certificado."
	case f.Stage == "descubrimiento":
		return "jighub tiene que poder leer /.well-known/openid-configuration del emisor por https."
	}
	return ""
}

// ssoFailures lee las últimas entradas rechazadas de la organización.
func (s *Service) ssoFailures(ctx context.Context, org uuid.UUID) ([]SSOFailure, error) {
	var rows []store.ListSSOFailuresRow
	err := s.tx(ctx, &org, func(q *store.Queries) (err error) {
		rows, err = q.ListSSOFailures(ctx, store.ListSSOFailuresParams{OrgID: &org, Limit: ssoFailuresOnPage})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := make([]SSOFailure, 0, len(rows))
	for _, r := range rows {
		out = append(out, SSOFailure{At: r.At.Time, IP: r.Ip, Stage: detailString(r.Detail, "etapa"), Reason: detailString(r.Detail, "motivo")})
	}
	return out, nil
}
