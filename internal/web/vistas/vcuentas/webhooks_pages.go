package vcuentas

import (
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
)

// HookRow es un webhook para pintar.
type HookRow struct {
	webhooks.Hook
	Href      string
	EventText string
}

// DeliveryRow es una entrega para pintar.
type DeliveryRow struct {
	webhooks.Delivery
	EventLabel string
	Pretty     string // cuerpo enviado, con sangría
}

// WebhooksVM sirve las tres pantallas: lista, detalle y secreto recién creado.
type WebhooksVM struct {
	vbase.Page
	Org     bool // alcance: la organización entera
	Base    string
	PS      vbase.ProjectSettingsVM // alcance de proyecto: pestañas de ajustes
	OV      vbase.OrgVM             // alcance de organización: cabecera con pestañas
	Hooks   []HookRow
	Hook    *HookRow
	Rows    []DeliveryRow
	Next    string // cursor de «Más antiguas»
	Secret  string // solo justo tras crear o rotar
	Types   []webhooks.Type
	Max     int
	Private bool // esta instalación entrega también a http y a redes privadas
	// HistoryDays es el plazo del historial de entregas; 0, no se pudo leer.
	HistoryDays int
	// DailyHour y DailyZone rellenan el formulario del parte diario.
	DailyHour int
	DailyZone string
}

// hasFailed dice si en la página hay alguna entrega que reenviar en tanda; las pruebas no van en ella.
func hasFailed(rows []DeliveryRow) bool {
	return slices.ContainsFunc(rows, func(d DeliveryRow) bool { return d.State == "failed" && d.EventType != webhooks.Ping })
}

// hookScopeKey dice qué opción de «Qué recibe» corresponde a una lista de eventos.
func hookScopeKey(events []string) string {
	events = slices.DeleteFunc(slices.Clone(events), webhooks.Explicit)
	if len(events) == 1 && events[0] == webhooks.Wildcard {
		return "todos"
	}
	ex := webhooks.ExceptionTypes()
	if len(events) == len(ex) {
		same := true
		for _, e := range events {
			if !webhooks.Matches(ex, e) {
				same = false
			}
		}
		if same {
			return "excepciones"
		}
	}
	return "elegir"
}

func hasEvent(events []string, name string) bool { return webhooks.Matches(events, name) }

// historyText dice cuánto se guarda el historial de entregas.
func historyText(ctx context.Context, days int) string {
	if days <= 0 {
		return textos.CuentasTokensHistPlazo.T(ctx)
	}
	return textos.CuentasTokensHistDias.T(ctx, days)
}

// hookWhen es vbase.FechaHora en el idioma de quien mira.
func hookWhen(ctx context.Context, t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return idioma.DiaHora(ctx, t.Local())
}

// headerLines pinta unas cabeceras, una por línea y en orden.
func headerLines(h map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(h)) {
		b.WriteString(k + ": " + h[k] + "\n")
	}
	return b.String()
}
