package webhooks

import (
	"encoding/json"
	"strings"
)

// Microsoft Teams: los «Incoming Webhooks» de los conectores de Office 365 se retiraron en 2026. Lo que recibe hoy es un flujo
// de Workflows (disparador «When a Teams webhook request is received») con un mensaje que lleva una Adaptive Card.
// https://learn.microsoft.com/microsoftteams/platform/webhooks-and-connectors/how-to/add-incoming-webhook
// https://learn.microsoft.com/connectors/teams/#microsoft-teams-webhook

const (
	// teamsMaxBytes es el tope del mensaje entero: Teams rechaza los de más de 28 KB.
	teamsMaxBytes = 28_000
	teamsMaxTitle = 250
	teamsMaxText  = 2000
	teamsMaxLink  = 2048
)

// El texto de la gente va en `TextRun`, que según el esquema no interpreta markdown. Algún cliente lo interpreta igual, así que
// además se parte lo que haría un enlace con otro nombre (`](`) o una etiqueta (`<at>`) con un espacio de ancho cero. Las
// menciones de Teams necesitan la lista `msteams.entities`, que nunca se envía.
var teamsMarks = strings.NewReplacer("]", "]\u200b", "<", "<\u200b")

func escapeTeams(t string) string { return teamsMarks.Replace(t) }

// TeamsBody da formato de mensaje con Adaptive Card para un flujo de Workflows de Teams.
func TeamsBody(e Envelope) []byte {
	s := chatSummary(e)
	title := clip(oneLine(s.Title), teamsMaxTitle)
	detail := clip(s.Detail, teamsMaxText)
	link := webURL(s.URL)
	footer := ""
	if e.Project != nil {
		footer = clip(e.Org+"/"+e.Project.Slug, teamsMaxTitle)
	}
	own := link != "" && ownURL(e, link)
	for {
		b := teamsCard(s.Severity, title, detail, link, footer, own)
		switch {
		case len(b) <= teamsMaxBytes:
			return b
		case len([]rune(detail)) > 1: // primero se recorta el detalle
			detail = clip(detail, len([]rune(detail))/2)
		case detail != "":
			detail = ""
		case link != "": // y si aun así no cabe, va sin enlace
			link = ""
		default:
			return b // título y pie ya van recortados: aquí no se llega
		}
	}
}

func teamsCard(severity, title, detail, link, footer string, own bool) []byte {
	run := func(text string, more map[string]any) map[string]any {
		r := map[string]any{"type": "TextRun", "text": escapeTeams(text)}
		for k, v := range more {
			r[k] = v
		}
		return map[string]any{"type": "RichTextBlock", "inlines": []any{r}}
	}
	color := map[string]string{"ok": "good", "warn": "warning", "info": "accent"}[severity]
	if color == "" {
		color = "default"
	}
	body := []any{run(title, map[string]any{"weight": "bolder", "color": color})}
	if detail != "" {
		body = append(body, run(detail, nil))
	}
	var actions []any
	switch {
	case link == "":
	case own && len(link) <= teamsMaxLink:
		actions = append(actions, map[string]any{"type": "Action.OpenUrl", "title": "Abrir en jighub", "url": link}) // idioma: no
	default: // fuera de jighub (la CI): se ve adónde lleva; si no cabe entera, no se puede pulsar
		var more map[string]any
		if len(link) <= teamsMaxLink {
			more = map[string]any{"selectAction": map[string]any{"type": "Action.OpenUrl", "url": link}}
		}
		body = append(body, run(clip(link, teamsMaxLink), more))
	}
	if footer != "" {
		body = append(body, run(footer, map[string]any{"isSubtle": true, "size": "small"}))
	}
	card := map[string]any{"$schema": "http://adaptivecards.io/schemas/adaptive-card.json", "type": "AdaptiveCard", "version": "1.2", "body": body}
	if len(actions) > 0 {
		card["actions"] = actions
	}
	b, _ := json.Marshal(map[string]any{"type": "message", "attachments": []any{
		map[string]any{"contentType": "application/vnd.microsoft.card.adaptive", "contentUrl": nil, "content": card},
	}})
	return b
}
