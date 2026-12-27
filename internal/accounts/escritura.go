package accounts

// Topes de lo que se escribe en la conversación: comentarios, ediciones, descripciones, revisiones, issues y discusiones. Sin
// ellos una sola cuenta llena el disco (40 KiB por texto, y cada edición guarda el anterior). Cuentan por persona (los agentes,
// contra quien responde por ellos) y, sumados, por proyecto. Se comprueban en el servicio (conv.Meter), así web, API y MCP
// responden igual. No alcanzan a lo que escribe jighub solo ni a la administración de la instalación (docs/CONVERSACION.md).

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
)

const (
	// Comentarios, ediciones, descripciones y revisiones de quien no tiene rol en el proyecto.
	CommentsPerHour = 60
	CommentsPerDay  = 300
	// Issues y discusiones nuevos (cada tipo por su lado) de quien no tiene rol; el de issues lo baja además su reputación.
	TopicsPerHour = 10
	TopicsPerDay  = 40
	// AgentIssuesPerDay es hasta dónde llega un agente, con rol o sin él: la cuenta es la de quien responde por él, así que lo
	// comparte con esa persona y con sus demás agentes.
	AgentIssuesPerDay = 10
	// TextBytesPerDay es lo que todo lo anterior puede sumar en 24 horas.
	TextBytesPerDay = 4 << 20
	// MemberWriteFactor multiplica todos los topes de cuenta para quien tiene un rol en el proyecto.
	MemberWriteFactor = 10
	// ProjectTextOutside es lo que puede sumar en un proyecto lo escrito por gente sin rol; ProjectText, todo junto. Aparte,
	// para que quien no es del proyecto no deje sin sitio a quienes sí.
	ProjectTextOutside = 100 << 20
	ProjectText        = 1 << 30
)

// TextLimit son los topes de texto (conv.Meter). La administración de la instalación está exenta.
type TextLimit struct {
	// HasRole dice si la cuenta tiene un rol en el proyecto; nil: nadie lo tiene.
	HasRole func(ctx context.Context, u store.User, project uuid.UUID) bool
	// IssuesPerDayOf es el cupo de issues por reputación de quien no tiene rol; nil: TopicsPerDay.
	IssuesPerDayOf func(ctx context.Context, u store.User) (int, error)
	// LabelsPer* son las etiquetas puestas y quitadas, con rol o sin él: cada una deja una entrada en la línea de tiempo y
	// avisa a los webhooks. NotesPer* son las notas de incidente de quien no tiene rol (con rol, por MemberWriteFactor): comparten
	// la cuenta con los comentarios. 0: sin tope. Los valores salen de la configuración (config.FromEnv).
	LabelsPerHour, LabelsPerDay int
	NotesPerHour, NotesPerDay   int
	Now                         func() time.Time // nil: time.Now
}

var _ conv.Meter = (*TextLimit)(nil)

func (l *TextLimit) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Charge apunta en la transacción de q que by escribe bytes en el proyecto, o devuelve un *Error que lo niega: KindRate si hay
// que esperar, KindConflict si el proyecto ya no admite más texto.
func (l *TextLimit) Charge(ctx context.Context, q *store.Queries, project, by uuid.UUID, kind string, bytes int) error {
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return err
	}
	account, limited, err := quotaSubject(ctx, q, by)
	if err != nil {
		return err
	}
	agentIssue := u.Kind == "agent" && kind == conv.WriteIssue // este alcanza también a los agentes de la administración
	if !limited && !agentIssue {
		return nil
	}
	// Sin proyecto escribe quien mantiene la organización.
	member := project == uuid.Nil || l.HasRole != nil && l.HasRole(ctx, u, project)
	if kind == conv.WriteLabel && l.LabelsPerHour <= 0 && l.LabelsPerDay <= 0 {
		return nil // sin tope y sin texto: no hay nada que contar
	}
	perHour, perDay, perBytes, what, err := l.caps(ctx, u, kind, member)
	if err != nil {
		return err
	}
	if err := q.LockTextLimit(ctx, account); err != nil {
		return err
	}
	// Abrir un issue o una discusión pasa además el tope de abiertos a la vez del proyecto (topes_abiertos.go).
	if err := l.CheckOpen(ctx, q, project, by, kind); err != nil {
		return err
	}
	now := l.now()
	since := pgtype.Timestamptz{Time: now.Add(-dailyWindow), Valid: true}
	if err := q.PruneTextWrites(ctx, store.PruneTextWritesParams{Account: account, Before: since}); err != nil {
		return err
	}
	rows, err := q.ListTextWrites(ctx, store.ListTextWritesParams{Account: account, Since: since})
	if err != nil {
		return err
	}
	// Los de este tipo, del más viejo al más nuevo: cabe otro cuando salgan de la ventana los que sobran.
	var day []time.Time
	total := int64(bytes)
	for _, r := range rows {
		total += int64(r.Bytes)
		if l.class(r.Kind) == l.class(kind) {
			day = append(day, r.CreatedAt.Time)
		}
	}
	var hour []time.Time
	for _, t := range day {
		if now.Sub(t) < time.Hour {
			hour = append(hour, t)
		}
	}
	var retry time.Time
	var said idioma.Texto // lo que cuentan los topes, para quien lo ve
	for _, t := range []idioma.Texto{textos.OrgCQueComentarios, textos.OrgCQueIssues, textos.OrgCQueDiscusiones, textos.OrgCQueEtiquetas,
		textos.OrgCQueNotas, textos.OrgCQueIssuesAgente} {
		if t.En(idioma.ES) == what {
			said = t
		}
	}
	var limit func(context.Context) string
	var hit Tope // las mismas cifras que limit, aparte
	if perHour > 0 && len(hour) >= perHour {
		retry = hour[len(hour)-perHour].Add(time.Hour)
		limit = func(ctx context.Context) string { return textos.OrgCPorHora.T(ctx, perHour, said.T(ctx)) }
		hit = Tope{Resource: writeResource(l.class(kind)), Limit: int64(perHour), Used: int64(len(hour)), Window: time.Hour}
	}
	if perDay > 0 && len(day) >= perDay {
		if t := day[len(day)-perDay].Add(dailyWindow); t.After(retry) {
			retry = t
			limit = func(ctx context.Context) string { return textos.OrgCEn24Horas.T(ctx, perDay, said.T(ctx)) }
			hit = Tope{Resource: writeResource(l.class(kind)), Limit: int64(perDay), Used: int64(len(day)), Window: dailyWindow}
		}
	}
	if kind != conv.WriteLabel && total > int64(perBytes) {
		over := total - int64(perBytes)
		for _, r := range rows {
			if over -= int64(r.Bytes); over <= 0 {
				if t := r.CreatedAt.Time.Add(dailyWindow); t.After(retry) {
					retry = t
					limit = func(ctx context.Context) string { return textos.OrgCTextoEn24Horas.T(ctx, perBytes>>20) }
					hit = Tope{Resource: "written_text", Limit: int64(perBytes), Used: total - int64(bytes), Unit: "bytes", Window: dailyWindow}
				}
				break
			}
		}
	}
	if !retry.IsZero() {
		if kind == conv.WriteIssue {
			obs.CountRateLimited(obs.LimiterCuotaIssues)
		}
		in, at := waitFor(retry, now)
		e := errVisto(KindRate, func(ctx context.Context) string { return textos.OrgCMaxEscritura.T(ctx, limit(ctx), in, at) })
		e.Retry, e.Tope = retry.Sub(now), &hit
		return e
	}
	if err := q.AddTextWrite(ctx, store.AddTextWriteParams{Account: account, Kind: kind, Bytes: int32(bytes), CreatedAt: pgtype.Timestamptz{Time: now, Valid: true}}); err != nil {
		return err
	}
	if !limited { // el issue de un agente de la administración gasta su cupo diario, pero no suma al proyecto: Release no lo restaría
		return nil
	}
	return l.stored(ctx, q, project, &by, bytes, !member)
}

// caps son los topes de la cuenta para un tipo de escritura de u, con rol en el proyecto o sin él, y cómo se llama lo que
// cuentan. Los usan Charge, que decide, y Usage (consumo.go), que los cuenta: no hay un segundo cálculo.
func (l *TextLimit) caps(ctx context.Context, u store.User, kind string, member bool) (perHour, perDay, perBytes int, what string, err error) {
	perHour, perDay, perBytes, what = CommentsPerHour, CommentsPerDay, TextBytesPerDay, textos.OrgCQueComentarios.En(idioma.ES)
	switch kind {
	case conv.WriteIssue:
		perHour, perDay, what = TopicsPerHour, TopicsPerDay, textos.OrgCQueIssues.En(idioma.ES)
		if !member && l.IssuesPerDayOf != nil {
			n, err := l.IssuesPerDayOf(ctx, u)
			if err != nil {
				return 0, 0, 0, "", err
			}
			if n > 0 && n < perDay {
				perDay = n
			}
		}
	case conv.WriteDiscussion:
		perHour, perDay, what = TopicsPerHour, TopicsPerDay, textos.OrgCQueDiscusiones.En(idioma.ES)
	case conv.WriteLabel:
		perHour, perDay, what = l.LabelsPerHour, l.LabelsPerDay, textos.OrgCQueEtiquetas.En(idioma.ES)
	case conv.WriteNote:
		perHour, perDay, what = l.NotesPerHour, l.NotesPerDay, textos.OrgCQueNotas.En(idioma.ES)
	}
	if member {
		perBytes *= MemberWriteFactor
		if kind != conv.WriteLabel {
			perHour, perDay = perHour*MemberWriteFactor, perDay*MemberWriteFactor
		}
	}
	if u.Kind == "agent" && kind == conv.WriteIssue && AgentIssuesPerDay < perDay {
		perDay, what = AgentIssuesPerDay, textos.OrgCQueIssuesAgente.En(idioma.ES)
	}
	return perHour, perDay, perBytes, what, nil
}

// Stored suma al proyecto texto que no escribe una cuenta a mano (lo importado), con el tope del proyecto y sin el de cuenta.
func (l *TextLimit) Stored(ctx context.Context, q *store.Queries, project uuid.UUID, bytes int) error {
	return l.stored(ctx, q, project, nil, bytes, false)
}

// stored suma al proyecto; author (nil: lo importado) es a quién se le apunta lo que pone de fuera.
func (l *TextLimit) stored(ctx context.Context, q *store.Queries, project uuid.UUID, author *uuid.UUID, bytes int, outside bool) error {
	if bytes <= 0 || project == uuid.Nil {
		return nil
	}
	p := store.AddProjectTextParams{ProjectID: project, Bytes: int64(bytes), Author: authorKey(author)}
	if outside {
		p.OutsideBytes = int64(bytes)
	}
	sum, err := q.AddProjectText(ctx, p)
	if err != nil {
		return err
	}
	if sum.Bytes > ProjectText {
		e := errCon1(KindConflict, textos.OrgCProyectoTextoLleno, ProjectText>>30)
		e.Tope = &Tope{Resource: "project_text", Limit: ProjectText, Used: sum.Bytes - int64(bytes), Unit: "bytes", How: "Borrar texto hace sitio."} // idioma: no, API
		return e
	}
	if outside && sum.OutsideBytes > ProjectTextOutside {
		e := errCon1(KindConflict, textos.OrgCProyectoTextoFuera, ProjectTextOutside>>20)
		e.Tope = &Tope{Resource: "project_text_outsiders", Limit: ProjectTextOutside, Used: sum.OutsideBytes - int64(bytes), Unit: "bytes", How: "Pide un rol en el proyecto a quien lo mantiene."} // idioma: no, API
		return e
	}
	// El texto cuenta en el espacio del dueño. Sumarlo en cada escritura sería caro: se mira la marca que deja el reparto.
	full, err := q.ProjectOwnerFull(ctx, project)
	if err != nil {
		return err
	}
	if full {
		return errFijo(KindConflict, textos.OrgCDuenoSinEspacio)
	}
	return nil
}

// Release devuelve al proyecto los bytes de un texto borrado que había escrito by (uuid.Nil: alguien con rol). Lo de la
// administración no se sumó y no se resta. El cupo de 24 horas de la cuenta no se devuelve: borrar y volver a escribir no lo salta.
func (l *TextLimit) Release(ctx context.Context, q *store.Queries, project, by uuid.UUID, bytes int) error {
	if bytes <= 0 || project == uuid.Nil {
		return nil
	}
	p := store.SubProjectTextParams{ProjectID: project, Bytes: int64(bytes)}
	if by != uuid.Nil {
		u, err := q.GetUser(ctx, by)
		if err != nil {
			return err
		}
		_, limited, err := quotaSubject(ctx, q, by)
		if err != nil || !limited {
			return err
		}
		p.Author = authorKey(&by)
		if l.HasRole == nil || !l.HasRole(ctx, u, project) {
			p.OutsideBytes = int64(bytes)
		}
	}
	return q.SubProjectText(ctx, p)
}

// Move resta de from los bytes de un texto de by que se traslada y suma en to los de su copia, con los topes de texto del
// proyecto de destino. No gasta cupo de la cuenta.
func (l *TextLimit) Move(ctx context.Context, q *store.Queries, from, to, by uuid.UUID, out, in int) error {
	// Las filas de texto de los dos proyectos se cogen ya y en orden de id: dos traslados en sentidos opuestos (A→B y B→A) se
	// esperan en vez de abrazarse. Sumar cero bloquea la fila.
	first, second := from, to
	if second.String() < first.String() {
		first, second = second, first
	}
	for _, id := range []uuid.UUID{first, second} {
		if _, err := q.AddProjectText(ctx, store.AddProjectTextParams{ProjectID: id}); err != nil {
			return err
		}
	}
	if err := l.Release(ctx, q, from, by, out); err != nil {
		return err
	}
	_, limited, err := quotaSubject(ctx, q, by)
	if err != nil || !limited {
		return err
	}
	u, err := q.GetUser(ctx, by)
	if err != nil {
		return err
	}
	return l.stored(ctx, q, to, &by, in, l.HasRole == nil || !l.HasRole(ctx, u, to))
}

// authorKey es la clave de un autor en project_text.outside_by.
func authorKey(by *uuid.UUID) *string {
	if by == nil {
		return nil
	}
	k := by.String()
	return &k
}

// writeResource es el nombre estable, en `error.details.resource`, de lo que cuenta un tope por tiempo.
func writeResource(class string) string {
	switch class {
	case conv.WriteIssue:
		return "new_issues"
	case conv.WriteDiscussion:
		return "new_discussions"
	case conv.WriteLabel:
		return "label_changes"
	case conv.WriteNote:
		return "incident_notes"
	}
	return "text_writes"
}

// class es textClass, salvo las notas sin tope: van aparte, para que no gasten el cupo de comentarios.
func (l *TextLimit) class(kind string) string {
	if kind == conv.WriteNote && l.NotesPerHour <= 0 && l.NotesPerDay <= 0 {
		return kind
	}
	return textClass(kind)
}

// textClass junta lo que cuenta contra el mismo tope: los comentarios van juntos; issues y discusiones, cada uno aparte.
func textClass(kind string) string {
	if kind == conv.WriteIssue || kind == conv.WriteDiscussion || kind == conv.WriteLabel {
		return kind
	}
	return conv.WriteComment
}
