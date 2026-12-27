package secreports

// Los avisos de un reporte van directos a la bandeja, sin pasar por el registro de eventos (ni webhooks, ni actividad, ni API
// de eventos) y sin título ni texto: los usan la web y la API.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Los textos de los avisos; detrás va «organización/proyecto».
const (
	NoticeNew     = "Reporte de seguridad nuevo en "                     // idioma: no (clave de noticeTexts)
	NoticeMessage = "Mensaje nuevo en un reporte de seguridad de "       // idioma: no (clave de noticeTexts)
	NoticeReply   = "Te respondieron en un reporte de seguridad de "     // idioma: no (clave de noticeTexts)
	NoticeState   = "Cambió el estado de tu reporte de seguridad en "    // idioma: no (clave de noticeTexts)
	NoticePublish = "Se publicó el aviso de tu reporte de seguridad en " // idioma: no (clave de noticeTexts)
)

// noticeTexts es cada aviso en los dos idiomas, para escribirlo en el de quien lo recibe.
var noticeTexts = map[string]idioma.Con1[string]{
	NoticeNew: textos.EnjambreAgentesReporteNuevo, NoticeMessage: textos.EnjambreAgentesReporteMensaje, NoticeReply: textos.EnjambreAgentesReporteRespuesta,
	NoticeState: textos.EnjambreAgentesReporteEstado, NoticePublish: textos.EnjambreAgentesReportePublicado,
}

// Maintainers son las personas que mantienen el proyecto.
func Maintainers(ctx context.Context, q store.Querier, az *authz.Authorizer, p store.Project) ([]uuid.UUID, error) {
	return notify.AuthzDirectory{Q: q, A: az}.Approvers(ctx, p)
}

// Reporter es quien lo envió, o nadie si su cuenta ya no está.
func Reporter(r Report) []uuid.UUID {
	if r.ReporterID == uuid.Nil {
		return nil
	}
	return []uuid.UUID{r.ReporterID}
}

// Notify deja el aviso del reporte id en la bandeja de cada destinatario que todavía lee el proyecto, salvo except (quien lo
// causó). full es «organización/proyecto».
func Notify(ctx context.Context, q store.Querier, p store.Project, full string, id, except uuid.UUID, targets []uuid.UUID, what string) error {
	title := what + full
	href := "/" + full + "/reportes-de-seguridad/" + id.String()
	subject := "reporte " + id.String()
	kind := string(notify.KindSecurityReport)
	readers := notify.NewReader(q)
	var failed []error
	for _, user := range targets {
		if user == except {
			continue
		}
		if ok, err := readers.UserSees(ctx, user, kind, p.ID); err != nil || !ok {
			failed = append(failed, err)
			continue
		}
		if text, ok := noticeTexts[what]; ok {
			u, err := q.GetUser(ctx, user)
			if err != nil {
				failed = append(failed, err)
				continue
			}
			title = text.T(idioma.Con(ctx, u.Language), full)
		}
		_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{
			UserID: user, ProjectID: &p.ID, Kind: kind, Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = q.InsertNotification(ctx, store.InsertNotificationParams{
				UserID: user, ProjectID: &p.ID, Kind: kind, Urgency: string(notify.Immediate), Subject: subject, Title: title, Href: href, Detail: []byte("{}"),
			})
		}
		failed = append(failed, err)
	}
	return errors.Join(failed...)
}
