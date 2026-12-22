package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/google/uuid"

	"jighub/internal/secretbox"
	"jighub/internal/store"
)

// Avisos a Telegram por la Bot API (`sendMessage`). La persona no da una dirección: da el token del bot y el chat. El token va
// en la ruta de cada petición, así que se guarda cifrado, no sale del servicio y se quita de todo lo que se anota.
// https://core.telegram.org/bots/api#sendmessage

// FormatTelegram es el formato de webhook que escribe en un chat de Telegram.
const FormatTelegram = "telegram"

const (
	telegramAPI = "https://api.telegram.org"
	// telegramMaxText es el tope de `text`; se cuenta en unidades UTF-16, que nunca da menos que Telegram.
	telegramMaxText  = 4096
	telegramMaxTitle = 500
	telegramMaxFoot  = 200
	telegramMaxLink  = 2048
	// maxRetryAfter es lo más que se espera porque lo pida el destino.
	maxRetryAfter = time.Hour
)

// Errores de un webhook de Telegram. Ninguno repite lo que se escribió.
var (
	ErrTelegramToken = errors.New("falta el token del bot o no es válido: pégalo entero como lo da @BotFather (número, dos puntos y la clave)")
	ErrTelegramChat  = errors.New("falta el chat o no es válido: un número (el de un grupo empieza por -) o el @nombre de un canal")
	ErrTelegramURL   = errors.New("un webhook de Telegram no lleva dirección: deja ese campo vacío y da el token del bot y el chat")
	ErrURLIsTelegram = errors.New("para avisar a Telegram elige el formato telegram y da el token del bot y el chat, no una dirección")
)

var (
	telegramToken = regexp.MustCompile(`^[0-9]{1,20}:[A-Za-z0-9_-]{20,100}$`) // sin nada que cambie la ruta
	telegramChat  = regexp.MustCompile(`^(-?[0-9]{1,20}|@[A-Za-z][A-Za-z0-9_]{3,31})$`)
)

func isTelegramHost(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && strings.EqualFold(strings.TrimSuffix(u.Hostname(), "."), "api.telegram.org")
}

// cleanTelegram valida el chat y, si viene, el token. Que haga falta un token lo decide quien llama.
func (s *Service) cleanTelegram(in Input) (Input, error) {
	if in.URL != "" {
		return in, ErrTelegramURL
	}
	in.Chat, in.Token = strings.TrimSpace(in.Chat), strings.TrimSpace(in.Token)
	if !telegramChat.MatchString(in.Chat) {
		return in, ErrTelegramChat
	}
	if in.Token != "" && !telegramToken.MatchString(in.Token) {
		return in, ErrTelegramToken
	}
	in.URL = s.telegramAPI // lo que se guarda como dirección: la de la Bot API, sin el token
	return in, nil
}

// El token cifrado va atado a su fila: no se abre si se copia a otro webhook ni como otro secreto.
func telegramAAD(id uuid.UUID) string { return "webhook-token:" + id.String() }

// setTelegram guarda el chat y el token de un webhook. Sin token nuevo se conserva `keep`; fuera de Telegram se borran.
func (s *Service) setTelegram(ctx context.Context, id uuid.UUID, in Input, keep []byte) (store.Webhook, error) {
	p := store.SetWebhookTelegramParams{ID: id}
	if in.Format == FormatTelegram {
		p.TelegramChat, p.TokenSealed = in.Chat, keep
		if in.Token != "" {
			sealed, err := secretbox.Seal(s.master, telegramAAD(id), []byte(in.Token))
			if err != nil {
				return store.Webhook{}, err
			}
			p.TokenSealed = sealed
		}
	}
	return s.q.SetWebhookTelegram(ctx, p)
}

// atomic mete lo que haga fn en una transacción si la cola sabe abrirla.
func (s *Service) atomic(ctx context.Context, fn func(context.Context) error) error {
	if a, ok := s.enq.(Atomic); ok && !s.Inline {
		return a.Atomically(ctx, fn)
	}
	return fn(ctx)
}

// sendTo es la dirección a la que se hace la petición y el token que hay que quitar de lo que se anote. En Telegram la
// dirección se arma aquí y no se toma de la fila: el token solo viaja a la Bot API.
func (s *Service) sendTo(w store.Webhook) (address, token string, err error) {
	if w.Format != FormatTelegram {
		return w.Url, "", nil
	}
	b, err := secretbox.Open(s.master, telegramAAD(w.ID), w.TokenSealed)
	if err != nil {
		return "", "", err
	}
	return s.telegramAPI + "/bot" + string(b) + "/sendMessage", string(b), nil
}

// scrub quita de un texto ajeno (la respuesta del destino, un error de red) la dirección y el token.
func scrub(text, address, token string) string {
	if _, key, ok := strings.Cut(token, ":"); ok {
		text = strings.ReplaceAll(text, token, hidden)
		text = strings.ReplaceAll(text, key, hidden)
	}
	return redact(text, address)
}

// telegramReply es lo que se toma de una respuesta: la explicación y cuánto pide esperar. Lo demás (el mensaje enviado, con los
// datos del chat) no se guarda.
func telegramReply(raw []byte) (description string, retryAfter time.Duration) {
	var r struct {
		OK          bool   `json:"ok"`
		Description string `json:"description"`
		Parameters  struct {
			RetryAfter int64 `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &r) != nil || r.OK {
		return "", 0
	}
	if n := r.Parameters.RetryAfter; n > 0 {
		retryAfter = maxRetryAfter
		if n < int64(maxRetryAfter/time.Second) {
			retryAfter = time.Duration(n) * time.Second
		}
	}
	return r.Description, retryAfter
}

// Sin `parse_mode` no hay formato ni enlaces con otro nombre, pero Telegram reconoce por su cuenta menciones (`@alguien`),
// órdenes (`/orden`) y enlaces `tg://`: se parten con un espacio de ancho cero.
var (
	telegramMention = regexp.MustCompile(`@([\p{L}\p{N}_])`)
	telegramCommand = regexp.MustCompile(`(^|[^\p{L}\p{N}_/.:])/([\p{L}\p{N}_])`)
	telegramScheme  = regexp.MustCompile(`(?i)\b(tg):`)
)

func escapeTelegram(t string) string {
	t = telegramMention.ReplaceAllString(t, "@\u200b$1")
	t = telegramCommand.ReplaceAllString(t, "$1/\u200b$2")
	return telegramScheme.ReplaceAllString(t, "$1\u200b:")
}

func utf16Len(s string) (n int) {
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// clipUTF16 recorta a `max` unidades UTF-16, sin partir un carácter.
func clipUTF16(s string, max int) string {
	if utf16Len(s) <= max {
		return s
	}
	n := 0
	for i, r := range s {
		if n += utf16.RuneLen(r); n > max-1 { // sitio para «…»
			return s[:i] + "…"
		}
	}
	return s
}

// TelegramBody arma la petición de `sendMessage`: texto plano, sin `parse_mode` y sin vista previa de enlaces.
func TelegramBody(e Envelope, chat string) []byte {
	s := chatSummary(e)
	title := clipUTF16(escapeTelegram(oneLine(s.Title)), telegramMaxTitle)
	link := webURL(s.URL)
	if len(link) > telegramMaxLink { // una dirección cortada llevaría a otro sitio
		link = ""
	}
	foot := ""
	if e.Project != nil {
		foot = clipUTF16(escapeTelegram(e.Org+"/"+e.Project.Slug), telegramMaxFoot)
	}
	// La dirección va siempre entera y a la vista; lo que se recorta es el detalle.
	room := telegramMaxText - utf16Len(title) - utf16Len(link) - utf16Len(foot) - 8
	parts := []string{title}
	if detail := escapeTelegram(s.Detail); detail != "" {
		parts = append(parts, clipUTF16(detail, room))
	}
	for _, p := range []string{link, foot} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	b, _ := json.Marshal(map[string]any{"chat_id": chat, "text": strings.Join(parts, "\n\n"), "link_preview_options": map[string]any{"is_disabled": true}})
	return b
}
