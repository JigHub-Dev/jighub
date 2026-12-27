package accounts

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/textos"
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
func (f SSOFailure) Where() string { return f.WhereIn(enEspanol) }

// WhereIn es Where en el idioma de ctx.
func (f SSOFailure) WhereIn(ctx context.Context) string {
	switch f.Stage {
	case "descubrimiento": // idioma: no, se busca en lo guardado
		return textos.OrgHSSOBuscar.T(ctx)
	case "petición": // idioma: no, se busca en lo guardado
		return textos.OrgHSSOPreparar.T(ctx)
	case "proveedor":
		return textos.OrgHSSONoAutorizo.T(ctx)
	case "secreto", "claves":
		return textos.OrgHSSOClaves.T(ctx)
	case "id_token":
		return textos.OrgHSSOIdToken.T(ctx)
	case "respuesta", "replay", "relay", "formulario":
		return textos.OrgHSSORespuesta.T(ctx)
	case "state", "código", "ceremonia", "cuenta", "confirmación": // idioma: no, se busca en lo guardado
		return textos.OrgHSSONavegador.T(ctx)
	case "prueba":
		return textos.OrgHSSOPrueba.T(ctx)
	case "inactiva":
		return textos.OrgHSSOInactiva.T(ctx)
	}
	return textos.OrgHSSOReglas.T(ctx)
}

// Hint dice qué revisar; vacío si el motivo ya lo dice todo.
func (f SSOFailure) Hint() string { return f.HintIn(enEspanol) }

// HintIn es Hint en el idioma de ctx.
func (f SSOFailure) HintIn(ctx context.Context) string {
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
		return textos.OrgHPistaCliente.T(ctx)
	case has("redirect_uri"):
		return textos.OrgHPistaRetorno.T(ctx)
	case has("access_denied"):
		return textos.OrgHPistaNoAsignada.T(ctx)
	case has("invalid_scope"):
		return textos.OrgHPistaPermisos.T(ctx)
	case has("destination", "recipient"):
		return textos.OrgHPistaACS.T(ctx)
	case has("audiencia"):
		return textos.OrgHPistaAudiencia.T(ctx)
	case has("descifrar"):
		return textos.OrgHPistaCifrado.T(ctx)
	case has("certificado", "firma", "firmad", "signature"):
		return textos.OrgHPistaFirma.T(ctx)
	case has("reloj", "venció", "todavía no es válida", "fechada en el futuro", "expired"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaHora.T(ctx)
	case has("nameid"):
		return textos.OrgHPistaNameID.T(ctx)
	case has("entityid configurado", "issuer"):
		return textos.OrgHPistaEmisor.T(ctx)
	case has("no envió tu correo"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaSinCorreo.T(ctx)
	case has("no está verificado"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaSinVerificar.T(ctx)
	case has("dominio verificado"):
		return textos.OrgHPistaDominio.T(ctx)
	case has("alta automática está apagada"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaAlta.T(ctx)
	case has("ya existe una cuenta"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaVincular.T(ctx)
	case has("relaystate", "(state)", "inresponseto") || f.Stage == "ceremonia":
		return textos.OrgHPistaCaducada.T(ctx)
	case has("cambió la clave maestra"): // idioma: no, se busca en lo guardado
		return textos.OrgHPistaClaveMaestra.T(ctx)
	case f.Stage == "descubrimiento":
		return textos.OrgHPistaDescubrimiento.T(ctx)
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
