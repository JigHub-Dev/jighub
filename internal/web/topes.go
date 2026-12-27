package web

// El aviso de los topes por tiempo en la web: 429 con Retry-After, y el texto dice qué tope es, cuánto y cuándo reintentar.
// A un envío de htmx se le repite en la cabecera (envio.go): sin ella la página solo enseña «demasiadas peticiones».

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
)

// wait es cuánto falta para que vuelva a caber un intento de key; 0 si ya cabe.
func (l *limiter) wait(key string) time.Duration {
	key = tope.OriginKey(key)
	l.mu.Lock()
	defer l.mu.Unlock()
	hits := l.hits[key]
	if len(hits) < l.max {
		return 0
	}
	// Cabe cuando salga de la ventana el más viejo de los que sobran.
	return max(time.Until(hits[len(hits)-l.max].Add(l.window)), time.Second)
}

// refusal es el aviso completo a quien l acaba de negar, y lo que le falta. what dice qué se cuenta, ya en el idioma de ctx.
func (l *limiter) refusal(ctx context.Context, key, what string) (string, time.Duration) {
	d := l.wait(key)
	return textos.EnjambreAccesoMaximoDe.T(ctx, fmt.Sprintf("%d %s", l.max, what), tope.EveryIn(ctx, l.window), tope.Wait(d)), d
}

// oauthAllow es allow para /oauth: al negar, da el aviso completo y lo que falta.
func (l *limiter) oauthAllow(key string) (over string, retry time.Duration, ok bool) {
	if l.allow(key) {
		return "", 0, true
	}
	over, retry = l.refusal(idioma.Con(context.Background(), "es"), key, "peticiones de OAuth desde tu conexión") // idioma: no
	return over, retry, false
}

// granted apunta un canje bueno: cuenta contra su cuenta y devuelve el cupo que tomó de la dirección. Si la cuenta ya
// gastó el suyo, se queda en el de la dirección: nunca se niega una respuesta ya emitida.
func granted(byIP, byAccount *limiter) func(context.Context, string, string) {
	return func(ctx context.Context, ip, account string) {
		if !byAccount.allow("cuenta:" + account) {
			return
		}
		byIP.refund(ip)
		tope.Proven(ctx, tope.ByBody, account)
	}
}

// ownLimited frena por cuenta los pasos de quien ya entró (confirmar que es él, añadir una passkey), y dice si lo hizo.
func (s *Server) ownLimited(w http.ResponseWriter, r *http.Request, u store.User) bool {
	key := "cuenta:" + u.ID.String()
	if s.limit.allow(key) {
		return false
	}
	s.writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": overRate(w, r, s.limit, key, textos.EnjambreAccesoPasosPasskey.T(r.Context()))})
	return true
}

// rateReply prepara una respuesta 429: Retry-After con lo que falta (0: no se pone) y el motivo para htmx.
func rateReply(w http.ResponseWriter, r *http.Request, d time.Duration, msg string) {
	tope.SetRetryAfter(w.Header(), d)
	setNotice(w, r, msg)
}

// overRate prepara el 429 de un limitador y devuelve el aviso, que quien llama enseña a su manera.
func overRate(w http.ResponseWriter, r *http.Request, l *limiter, key, what string) string {
	msg, d := l.refusal(r.Context(), key, what)
	rateReply(w, r, d, msg)
	return msg
}

// limitStatus es 429, ya preparado, si err es un tope por tiempo; si no, status.
func limitStatus(w http.ResponseWriter, r *http.Request, err error, status int) int {
	d := tope.RetryIn(err)
	if d <= 0 {
		return status
	}
	rateReply(w, r, d, vbase.Capitalize(idioma.Mensaje(r.Context(), err)))
	return http.StatusTooManyRequests
}

// entryTries es lo que cuenta s.limit: los pasos para entrar.
var entryTries = textos.EnjambreAccesoIntentosEntrada

// codeTries es lo que cuenta s.codeLimit: los formularios que prueban códigos.
var codeTries = textos.EnjambreAccesoCodigosProbados

// entryLimited frena por IP los pasos de entrada que contestan con una página, y dice si lo hizo.
func (s *Server) entryLimited(w http.ResponseWriter, r *http.Request) bool {
	ip := clientIP(r)
	if s.limit.allow(ip) {
		return false
	}
	s.fail(w, r, http.StatusTooManyRequests, textos.EnjambreAccesoDemasiadosIntentos.T(r.Context()), overRate(w, r, s.limit, ip, entryTries.T(r.Context())))
	return true
}
