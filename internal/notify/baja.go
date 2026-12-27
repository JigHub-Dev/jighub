package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Categorías del correo de avisos: cada una tiene su interruptor y su enlace de baja.
const (
	CatMention = "mencion"
	CatReply   = "respuesta"
	CatReview  = "revision"
	CatMerge   = "union"
	CatProject = "proyecto" // excepciones de operación; apagadas salvo que se enciendan los inmediatos
	CatDigest  = "resumen"
	// CatInvite es una invitación por contestar: alguien espera respuesta, así que sale aunque no haya encendido los inmediatos. Se
	// apaga como lo demás dirigido a la persona.
	CatInvite = "invitacion"
	// CatExpiry es que una credencial que administra la persona caduque: llega salvo que lo apague.
	CatExpiry = "caducidad"
	// CatFollow son las novedades de algo que la persona sigue (`follow_*` de la conversación): con interruptor propio, para que
	// darse de baja de ellas no apague lo que le dicen a ella.
	CatFollow = "seguimiento"
	// CatToday es el correo de «Hoy», diario o semanal: apagado hasta que se enciende.
	CatToday = "hoy"
	CatAll   = "todos" // solo existe en los enlaces de baja
)

// PersonalCategories es lo dirigido a la persona: llega por correo salvo que lo apague. En el orden de sus ajustes.
var PersonalCategories = []string{CatMention, CatReply, CatReview, CatMerge, CatInvite, CatExpiry, CatFollow}

var categoryLabels = map[string]idioma.Texto{
	CatMention: textos.EnjambreAgentesBajaMenciones,
	CatReply:   textos.EnjambreAgentesBajaRespuestas,
	CatReview:  textos.EnjambreAgentesBajaRevisiones,
	CatMerge:   textos.EnjambreAgentesBajaUniones,
	CatInvite:  textos.EnjambreAgentesBajaInvitaciones,
	CatExpiry:  textos.EnjambreAgentesBajaCaducidad,
	CatFollow:  textos.EnjambreAgentesBajaSeguidos,
	CatProject: textos.EnjambreAgentesBajaOperacion,
	CatDigest:  textos.EnjambreAgentesBajaResumenes,
	CatToday:   textos.EnjambreAgentesBajaHoy,
	CatAll:     textos.EnjambreAgentesBajaTodos,
}

// CategoryLabel es cómo se nombra una categoría a la persona.
func CategoryLabel(ctx context.Context, cat string) string {
	if label, ok := categoryLabels[cat]; ok {
		return label.T(ctx)
	}
	return ""
}

// UnsubscribePath es la página de baja: se abre sin sesión y la autoriza el token.
const UnsubscribePath = "/avisos/baja"

// UnsubscribeKey deriva de la clave maestra de la instalación la que firma los enlaces de baja.
func UnsubscribeKey(master []byte) []byte {
	mac := hmac.New(sha256.New, master)
	mac.Write([]byte("jighub:baja-correo:v1"))
	return mac.Sum(nil)
}

var tokenEncoding = base64.RawURLEncoding

func sign(key, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write(payload)
	return mac.Sum(nil)
}

// UnsubscribeToken firma «esta persona no quiere más esta categoría». No caduca (el enlace de un correo viejo tiene que
// seguir sirviendo) y no da acceso a nada: solo apaga.
func UnsubscribeToken(key []byte, user uuid.UUID, category string) string {
	payload := append(user[:], category...)
	return tokenEncoding.EncodeToString(payload) + "." + tokenEncoding.EncodeToString(sign(key, payload))
}

// ParseUnsubscribeToken comprueba la firma y devuelve de quién y de qué es el enlace.
func ParseUnsubscribeToken(key []byte, token string) (uuid.UUID, string, bool) {
	head, tail, ok := strings.Cut(token, ".")
	if !ok || len(key) == 0 || len(token) > 200 {
		return uuid.Nil, "", false
	}
	payload, err1 := tokenEncoding.DecodeString(head)
	mac, err2 := tokenEncoding.DecodeString(tail)
	if err1 != nil || err2 != nil || len(payload) <= 16 || !hmac.Equal(mac, sign(key, payload)) {
		return uuid.Nil, "", false
	}
	cat := string(payload[16:])
	if _, ok := categoryLabels[cat]; !ok {
		return uuid.Nil, "", false
	}
	return uuid.UUID(payload[:16]), cat, true
}

// Unsubscribe apaga el correo de una categoría. Solo apaga: no cambia la dirección ni los avisos de la web.
func Unsubscribe(ctx context.Context, q store.Querier, user uuid.UUID, category string) error {
	p := store.UnsubscribeMailParams{UserID: user, Off: []string{}}
	switch {
	case slices.Contains(PersonalCategories, category):
		p.Off = []string{category}
	case category == CatProject:
		p.StopImmediate = true
	case category == CatDigest:
		p.StopDigest = true
	case category == CatToday:
		return q.SetDailySummary(ctx, store.SetDailySummaryParams{UserID: user, Enabled: false})
	case category == CatAll:
		if err := q.SetDailySummary(ctx, store.SetDailySummaryParams{UserID: user, Enabled: false}); err != nil {
			return err
		}
		p.Off, p.StopImmediate, p.StopDigest = append(slices.Clone(PersonalCategories), CatToday), true, true
	default:
		return nil
	}
	return q.UnsubscribeMail(ctx, p)
}
