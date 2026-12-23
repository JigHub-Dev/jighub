package vadmin

import (
	"fmt"
	"jighub/internal/auditstream"
	"jighub/internal/web/vistas/vbase"
	"strconv"
	"time"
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

func StreamCount(n int64) string {
	if n == 1 {
		return "1 evento"
	}
	return strconv.FormatInt(n, 10) + " eventos"
}

// streamWait dice un tiempo en la unidad que se lee de un vistazo.
func streamWait(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "menos de 1 min"
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h %d min", int(d.Hours()), int(d.Minutes())%60)
	}
	return fmt.Sprintf("%d días", int(d.Hours())/24)
}

// streamBacklog es la línea de lo pendiente.
func streamBacklog(st auditstream.Stream, now time.Time) string {
	if st.Pending == 0 {
		return "Nada por enviar"
	}
	return StreamCount(st.Pending) + " por enviar, con " + streamWait(st.Lag(now)) + " de retraso"
}

// streamDroppedText dice lo que se descartó por pasar del máximo y cómo recuperarlo.
func streamDroppedText(st auditstream.Stream) string {
	msg := "Al pasar de " + strconv.Itoa(auditstream.MaxQueued) + " pendientes se descartó lo más antiguo: " + StreamCount(st.Dropped)
	if st.DroppedFrom != nil && st.DroppedTo != nil {
		msg += " (del " + vbase.Fecha(st.DroppedFrom.UTC()) + " al " + vbase.Fecha(st.DroppedTo.UTC()) + ")"
	}
	return msg + ". Se recupera con la exportación de la auditoría."
}

// streamDroppedHref es la auditoría filtrada por las fechas de lo descartado, desde donde se exporta.
func streamDroppedHref(audit string, st auditstream.Stream) string {
	if st.DroppedFrom == nil || st.DroppedTo == nil {
		return audit
	}
	return audit + "?desde=" + st.DroppedFrom.UTC().Format(time.DateOnly) + "&hasta=" + st.DroppedTo.UTC().Format(time.DateOnly)
}

func streamWhen(t *time.Time) string {
	if t == nil {
		return "Todavía no"
	}
	return vbase.FechaHora(*t)
}

func streamKindLabel(st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return "Cubo S3"
	}
	return streamFormatLabel(st.Format)
}

func streamFormatLabel(f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return "Splunk (HEC)"
	case auditstream.FormatDatadog:
		return "Datadog"
	}
	return "JSON por líneas"
}

func streamTarget(st auditstream.Stream) string {
	if st.Kind == auditstream.KindS3 {
		return st.URL + "/" + st.Bucket + "/" + st.Prefix
	}
	return st.URL
}

func streamFormatHint(f string) string {
	switch f {
	case auditstream.FormatSplunk:
		return "La dirección es la del HTTP Event Collector, terminada en /services/collector/event."
	case auditstream.FormatDatadog:
		return "La dirección es el intake de logs de tu sitio, terminada en /api/v2/logs."
	}
	return "Un hecho por línea, para tu propio receptor."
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
