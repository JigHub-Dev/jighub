package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/webhooks"
	"maps"
	"slices"
	"strings"
)

// HookRow es un webhook para pintar.
type HookRow struct {
	webhooks.Hook
	Href      string
	EventText string
	Last      string // estado de la última entrega: delivered | failed | ""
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
	Chat    []string // eventos por defecto de los formatos de chat
	Max     int
	NowText string
	Private bool // esta instalación entrega también a http y a redes privadas
	// DailyHour y DailyZone rellenan el formulario del parte diario.
	DailyHour int
	DailyZone string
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

// headerLines pinta unas cabeceras, una por línea y en orden.
func headerLines(h map[string]string) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(h)) {
		b.WriteString(k + ": " + h[k] + "\n")
	}
	return b.String()
}
