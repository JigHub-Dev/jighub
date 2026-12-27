package vadmin

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"jighub/internal/auditstream"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// AuditStreamsVM son las pantallas del envío: la lista (con el formulario de alta) o un destino.
type AuditStreamsVM struct {
	vbase.Page
	Org     *vbase.OrgVM
	Base    string
	Audit   string // la página de la auditoría
	Now     time.Time
	Private bool
	// la lista
	Streams []auditstream.Stream
	Kind    string // clase del destino que se está añadiendo
	// un destino
	Stream *auditstream.Stream
	Secret string // clave de firma recién creada: se enseña una vez
}

// StreamCount es cuántos hechos, con la palabra.
func StreamCount(ctx context.Context, n int64) string {
	if idioma.Actual(ctx) != idioma.ES {
		return textos.OrgANEvents.T(ctx, int(n))
	}
	if n == 1 {
		return textos.OrgANEvents.T(ctx, 1)
	}
	return strings.Replace("%s eventos", "%s", strconv.FormatInt(n, 10), 1) // idioma: no, sin punto de millar
}

// streamMaxQueued es el máximo de pendientes, con separador de miles.
func streamMaxQueued(ctx context.Context) string {
	if idioma.Actual(ctx) == idioma.ES {
		return vbase.Thousands(auditstream.MaxQueued)
	}
	return idioma.Numero(ctx, auditstream.MaxQueued)
}

// orgAHookHint es vbase.HookURLHint en el idioma de ctx.
func orgAHookHint(ctx context.Context, private bool) string {
	if private {
		return textos.OrgAHookPrivate.T(ctx)
	}
	return textos.OrgAHookPublic.T(ctx)
}

// streamWait dice un tiempo en la unidad que se lee de un vistazo.
func streamWait(ctx context.Context, d time.Duration) string {
	switch {
	case d < time.Minute:
		return textos.OrgAUnderMinute.T(ctx)
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return textos.OrgANDays.T(ctx, int(d.Hours())/24)
}

// streamBacklog es la línea de lo pendiente.
func streamBacklog(ctx context.Context, st auditstream.Stream, now time.Time) string {
	if st.Pending == 0 {
		return textos.OrgANothingToSend.T(ctx)
	}
	return textos.OrgABacklog.T(ctx, StreamCount(ctx, st.Pending), streamWait(ctx, st.Lag(now)))
}

// streamDroppedText dice lo que se descartó por pasar del máximo y cómo recuperarlo.
func streamDroppedText(ctx context.Context, st auditstream.Stream) string {
	msg := textos.OrgADropped.T(ctx, AdminNum(ctx, auditstream.MaxQueued), StreamCount(ctx, st.Dropped))
	if st.DroppedFrom != nil && st.DroppedTo != nil {
		msg += " " + textos.OrgADroppedRange.T(ctx, orgAFecha(ctx, st.DroppedFrom.UTC()), orgAFecha(ctx, st.DroppedTo.UTC()))
	}
	return msg + ". " + textos.OrgADroppedExport.T(ctx)
}

// streamDroppedHref es la auditoría filtrada por las fechas de lo descartado, desde donde se exporta.
func streamDroppedHref(audit string, st auditstream.Stream) string {
	if st.DroppedFrom == nil || st.DroppedTo == nil {
		return audit
	}
	return audit + "?desde=" + st.DroppedFrom.UTC().Format(time.DateOnly) + "&hasta=" + st.DroppedTo.UTC().Format(time.DateOnly)
}

func streamWhen(ctx context.Context, t *time.Time) string {
	if t == nil {
		return textos.OrgANotYet.T(ctx)
	}
	return orgAFechaHora(ctx, *t)
}

func streamKindLabel(ctx context.Context, st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return textos.OrgAS3Bucket.T(ctx)
	}
	return streamFormatLabel(ctx, st.Format)
}

func streamFormatLabel(ctx context.Context, f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return "Splunk (HEC)"
	case auditstream.FormatDatadog:
		return "Datadog"
	}
	return textos.OrgAJSONLines.T(ctx)
}

func streamTarget(st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return st.URL + "/" + st.Bucket + "/" + st.Prefix
	}
	return st.URL
}

func streamFormatHint(ctx context.Context, f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return textos.OrgAHintSplunk.T(ctx)
	case auditstream.FormatDatadog:
		return textos.OrgAHintDatadog.T(ctx)
	}
	return textos.OrgAHintJSONL.T(ctx)
}

// streamValue es el valor de un campo al cambiar un destino; vacío al dar de alta.
func streamValue(st *auditstream.Stream, field string) string {
	if st == nil {
		return ""
	}
	switch field {
	case "url":
		return st.URL
	case "cubo":
		return st.Bucket
	case "region":
		return st.Region
	case "prefijo":
		return st.Prefix
	case "clave_id":
		return st.AccessKeyID
	}
	return ""
}

func streamFormatChecked(st *auditstream.Stream, f string) bool {
	if st == nil {
		return f == auditstream.FormatJSONL
	}
	return st.Format == f
}
