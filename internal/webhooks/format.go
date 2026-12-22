package webhooks

import (
	"encoding/json"
	"net/url"
	"regexp"
	"strings"

	"jighub/internal/md"
)

// Los títulos, resúmenes y enlaces llevan texto que escribe cualquiera (issues, comentarios, la CI). En el chat no puede
// mencionar a nadie ni hacerse pasar por un enlace.

// SlackBody da formato de mensaje entrante de Slack (mrkdwn) a un evento.
func SlackBody(e Envelope) []byte {
	s := chatSummary(e)
	icon := map[string]string{"ok": ":white_check_mark:", "warn": ":warning:", "info": ":information_source:"}[s.Severity]
	head := oneLine(s.Title)
	link := webURL(s.URL)
	title := "*" + escapeSlack(head) + "*"
	switch {
	case link == "":
	case ownURL(e, link):
		title = "*<" + link + "|" + escapeSlack(head) + ">*"
	default: // fuera de jighub (la CI): se ve adónde lleva
		title += "\n<" + link + ">"
	}
	// verbatim: Slack no convierte por su cuenta nombres ni menciones; solo vale lo que va escrito como enlace.
	section := func(text string) map[string]any {
		return map[string]any{"type": "section", "text": map[string]any{"type": "mrkdwn", "text": text, "verbatim": true}}
	}
	blocks := []map[string]any{section(icon + " " + title)}
	if s.Detail != "" {
		blocks = append(blocks, section(escapeSlack(s.Detail)))
	}
	b, _ := json.Marshal(map[string]any{"text": escapeSlack(head), "blocks": blocks})
	return b
}

// massMention son las menciones a todos escritas a secas: hay receptores del formato de Slack que las entienden.
var massMention = regexp.MustCompile(`(?i)@(channel|here|everyone|all)\b`)

var slackEntities = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// escapeSlack deja el texto sin `<…>` (menciones y enlaces con otro nombre) y parte las menciones a todos.
func escapeSlack(t string) string {
	return massMention.ReplaceAllString(slackEntities.Replace(t), "@\u200b$1")
}

// discordMarks: sin `[` no hay enlace con otro nombre y sin `<` no hay mención. La barra invertida primero, para que la que
// escriba alguien no anule la nuestra.
var discordMarks = strings.NewReplacer(`\`, `\\`, "[", `\[`, "]", `\]`, "<", `\<`)

func escapeDiscord(t string) string { return discordMarks.Replace(t) }

func oneLine(t string) string { return strings.Join(strings.Fields(t), " ") }

// webURL devuelve la dirección si es http(s), sin los caracteres que cerrarían un enlace de Slack; si no, nada (`!channel` en
// el sitio de una dirección sería una mención).
func webURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return strings.NewReplacer("<", "%3C", ">", "%3E", "|", "%7C", " ", "%20").Replace(u.String())
}

// ownURL dice si la dirección es una página del proyecto en jighub: solo esas van detrás de un título.
func ownURL(e Envelope, link string) bool {
	return e.Project != nil && e.Project.URL != "" && strings.HasPrefix(link, e.Project.URL+"/")
}

// DiscordBody da formato de webhook de Discord (un embed) a un evento.
func DiscordBody(e Envelope) []byte {
	s := chatSummary(e)
	color := map[string]int{"ok": 0x2ea043, "warn": 0xd29922, "info": 0x2f5bea}[s.Severity]
	embed := map[string]any{"title": clip(escapeDiscord(oneLine(s.Title)), 250), "color": color, "timestamp": e.CreatedAt.Format("2006-01-02T15:04:05Z07:00")}
	detail := clip(escapeDiscord(s.Detail), 2000)
	switch link := webURL(s.URL); {
	case link == "":
	case ownURL(e, link):
		embed["url"] = link
	default: // fuera de jighub (la CI): se ve adónde lleva
		detail = strings.TrimPrefix(detail+"\n"+clip(link, 1500), "\n")
	}
	if detail != "" {
		embed["description"] = detail
	}
	if e.Project != nil {
		embed["footer"] = map[string]any{"text": e.Org + "/" + e.Project.Slug}
	}
	b, _ := json.Marshal(map[string]any{"username": "jighub", "allowed_mentions": map[string]any{"parse": []string{}}, "embeds": []any{embed}})
	return b
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// chatSummary es el resumen sin lo que se copiaría sin verse: un chat no avisa de ello.
func chatSummary(e Envelope) Summary {
	s := Summarize(e)
	for _, p := range []*string{&s.Title, &s.Detail} {
		clean, _ := md.CopyableText(*p)
		*p, _ = md.Flatten(clean)
	}
	return s
}
