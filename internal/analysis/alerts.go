package analysis

// El aviso de un resultado de seguridad grave nuevo: a la bandeja de quien mantiene el proyecto y, por OnAlert, a los webhooks
// que lo pidan. Va directo, sin pasar por el registro de eventos (ni actividad, ni señales en vivo, ni API de eventos), y sin
// mensaje, regla ni ruta: lo único que viaja del informe es el nombre de la herramienta, sin nada que se pueda pulsar.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Topes de los avisos.
const (
	MaxAlerted       = 10_000 // hallazgos apuntados por proyecto; los más viejos se olvidan
	MaxNoticesPerDay = 10     // tandas de aviso por proyecto y día; lo que no sale queda para un envío posterior
	maxToolName      = 40
)

// Alert es una tanda de resultados de seguridad graves de los que no se había avisado.
type Alert struct {
	Tx                    uint64
	Count, Critical, High int
	Tool                  string // ya sin formato ni enlaces
}

// graveResult dice si un resultado es de seguridad y crítico o alto.
func graveResult(r Result) bool { return r.Security && r.Rank <= 1 }

// audience es a quién se avisa.
type audience struct {
	users []uuid.UUID
	name  string // organización/proyecto
}

// audience reúne a quienes mantienen el proyecto y ven los resultados; vacío si el proyecto apagó el aviso. Un fallo se anota:
// no puede dejar el informe sin guardar.
func (s *Service) audience(ctx context.Context, p store.Project) audience {
	var to audience
	fail := func(err error) audience {
		slog.WarnContext(ctx, "análisis: no se pudo preparar el aviso", "proyecto", p.Slug, "error", err)
		return audience{}
	}
	set, err := s.Settings(ctx, p.ID)
	if err != nil {
		return fail(err)
	}
	if !set.Notify {
		return to
	}
	org, err := s.Q.OrgByID(ctx, p.OrgID)
	if err != nil {
		return fail(err)
	}
	to.name = org.Slug + "/" + p.Slug
	ids, err := notify.Maintainers(ctx, s.Q, authz.New(s.Q), p)
	if err != nil {
		return fail(err)
	}
	readers := notify.NewReader(s.Q)
	for _, id := range ids {
		if ok, err := readers.UserSees(ctx, id, string(notify.KindAnalysis), p.ID); err != nil {
			return fail(err)
		} else if ok {
			to.users = append(to.users, id)
		}
	}
	return to
}

// alert apunta los hallazgos graves de los informes vigentes recién guardados de los que no se avisó y deja el aviso, en una
// subtransacción: si falla, el informe entra igual y el siguiente envío lo intenta otra vez.
func (s *Service) alert(ctx context.Context, outer pgx.Tx, p store.Project, tx uint64, added []Report, to audience) Alert {
	out, err := alertIn(ctx, outer, p, tx, IDs(added, KindSARIF, IsCurrent), to)
	if err != nil {
		slog.WarnContext(ctx, "análisis: no se pudo avisar", "proyecto", p.Slug, "error", err)
		return Alert{}
	}
	return out
}

func alertIn(ctx context.Context, outer pgx.Tx, p store.Project, tx uint64, reports []uuid.UUID, to audience) (Alert, error) {
	out := Alert{Tx: tx}
	if len(reports) == 0 {
		return out, nil
	}
	nested, err := outer.Begin(ctx)
	if err != nil {
		return out, err
	}
	defer func() { _ = nested.Rollback(context.WithoutCancel(ctx)) }()
	q := store.New(nested)
	if n, err := q.CountAnalysisAlertBatches(ctx, p.ID); err != nil || n >= MaxNoticesPerDay {
		return out, err
	}
	rows, err := q.MarkAnalysisAlerts(ctx, store.MarkAnalysisAlertsParams{ProjectID: p.ID, ReportIds: reports})
	if err != nil || len(rows) == 0 {
		return out, err
	}
	for i, r := range rows {
		out.Count++
		if r.Rank == 0 {
			out.Critical++
		} else {
			out.High++
		}
		if name := neutralName(r.Tool); i == 0 {
			out.Tool = name
		} else if out.Tool != name {
			out.Tool = "varias herramientas" // idioma: no
		}
	}
	if err := q.PruneAnalysisAlerts(ctx, store.PruneAnalysisAlertsParams{ProjectID: p.ID, Keep: MaxAlerted}); err != nil {
		return Alert{}, err
	}
	title, body := alertText(out, to.name)
	detail, err := json.Marshal(map[string]any{"correo": notify.CatReview})
	if err != nil {
		return Alert{}, err
	}
	kind, href, at := string(notify.KindAnalysis), "/"+to.name+"/analisis", int64(tx)
	for _, user := range to.users {
		_, err := q.BumpRecentNotification(ctx, store.BumpRecentNotificationParams{UserID: user, ProjectID: &p.ID, Kind: kind,
			Subject: "analisis", Title: title, Body: body, Href: href, Detail: detail})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = q.InsertNotification(ctx, store.InsertNotificationParams{UserID: user, ProjectID: &p.ID, Kind: kind,
				Urgency: string(notify.Immediate), Subject: "analisis", Title: title, Body: body, Href: href, Tx: &at, Detail: detail})
		}
		if err != nil {
			return Alert{}, err
		}
	}
	if err := nested.Commit(ctx); err != nil {
		return Alert{}, err
	}
	return out, nil
}

func alertText(a Alert, project string) (title, body string) {
	title = fmt.Sprintf("%d resultados de seguridad graves nuevos en %s", a.Count, project) // idioma: no
	if a.Count == 1 {
		title = "Un resultado de seguridad grave nuevo en " + project // idioma: no
	}
	body = fmt.Sprintf("En @%d, según «%s»: %d de gravedad crítica y %d alta. Míralos en Análisis.", a.Tx, a.Tool, a.Critical, a.High) // idioma: no
	return title, body
}

// neutralName deja de un nombre que vino en el informe solo letras, cifras, espacios, «-», «_», «+» y el punto entre cifras:
// sin enlaces, menciones ni formato de chat o de correo.
func neutralName(s string) string {
	in := []rune(s)
	var b strings.Builder
	for i, c := range in {
		switch {
		case unicode.IsLetter(c), unicode.IsDigit(c), c == '-', c == '_', c == '+':
			b.WriteRune(c)
		case c == '.' && i > 0 && i+1 < len(in) && unicode.IsDigit(in[i-1]) && unicode.IsDigit(in[i+1]):
			b.WriteRune(c)
		default:
			b.WriteRune(' ')
		}
	}
	out := []rune(strings.Join(strings.Fields(b.String()), " "))
	if len(out) > maxToolName {
		out = out[:maxToolName]
	}
	if name := strings.TrimSpace(string(out)); name != "" {
		return name
	}
	return "herramienta sin nombre" // idioma: no
}

// handle es el nombre de la cuenta que envió, o vacío.
func (s *Service) handle(ctx context.Context, user uuid.UUID) string {
	u, err := s.Q.GetUser(context.WithoutCancel(ctx), user)
	if err != nil {
		return ""
	}
	return u.Handle
}
