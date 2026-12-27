package notify

import (
	"context"
	"crypto/x509"
	"errors"
	"net/mail"
	"net/smtp"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/estado"
	"jighub/internal/idioma"
	"jighub/internal/quota"
	"jighub/internal/secret"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/textos"
)

// MailConfig es la configuración del correo saliente, solo por entorno (nunca se inventan credenciales):
//
//	JIGHUB_SMTP_ADDR   host:puerto del servidor SMTP (vacío = el correo está apagado y los avisos solo van a la web)
//	JIGHUB_SMTP_USER   usuario (opcional; sin él se envía sin autenticar, por ejemplo a un relé local)
//	JIGHUB_SMTP_PASS   contraseña o token
//	JIGHUB_SMTP_FROM   remitente, por ejemplo «jighub <avisos@ejemplo.com>»
//
// DailyLimit (JIGHUB_MAIL_DAILY_LIMIT, config) es el tope de envíos al día; 0, sin tope. Reserve (JIGHUB_MAIL_RESERVE) es la
// parte de ese tope que los correos de avisos no pueden gastar. Ver cupo.go.
// Window (JIGHUB_MAIL_GROUP_MINUTES) es lo que se espera para juntar avisos cercanos en un correo, y lo mínimo entre dos
// correos de avisos a la misma persona; 0, sin espera. PerHour es el tope de correos de avisos por persona y hora
// (NoticesPerHour); 0, sin tope. UnsubKey firma los enlaces de baja (UnsubscribeKey): sin ella no sale
// ningún correo de avisos, porque todos tienen que poder apagarse desde el propio correo.
type MailConfig struct {
	Addr, User, Pass, From string
	BaseURL                string
	DailyLimit             int
	Reserve                int
	Window                 time.Duration
	PerHour                int
	UnsubKey               []byte
}

// MailFromEnv lee la configuración del entorno.
func MailFromEnv(baseURL string) MailConfig {
	return MailConfig{
		Addr: os.Getenv("JIGHUB_SMTP_ADDR"), User: os.Getenv("JIGHUB_SMTP_USER"), Pass: os.Getenv("JIGHUB_SMTP_PASS"),
		From: os.Getenv("JIGHUB_SMTP_FROM"), BaseURL: strings.TrimRight(baseURL, "/"),
	}
}

// Enabled dice si hay con qué enviar.
func (c MailConfig) Enabled() bool { return c.Addr != "" && c.From != "" }

// Plazos del envío. El de un mensaje es holgado a propósito: cortar antes de que el servidor conteste haría reenviar un
// correo que quizá sí aceptó.
var (
	raicesTLS     *x509.CertPool // las del sistema; las pruebas ponen las suyas
	plazoConexion = 30 * time.Second
	plazoMensaje  = 5 * time.Minute
	puertoTLS     = "465" // TLS desde el principio; las pruebas ponen el suyo
)

// Sender es el transporte de un correo, sin mirar el cupo: para enviar está Mailer.Deliver. Es una función para poder probar
// sin red. Con unsubscribe (la dirección de baja) el correo lleva las cabeceras de baja en un clic (RFC 2369 y 8058); con
// hilo, las que juntan los correos de una misma cosa.
type Sender func(to, subject, body, unsubscribe, hilo string) error

// SMTPSender envía por SMTP: en el puerto 465, con TLS desde el principio; en los demás, con STARTTLS si el servidor lo
// ofrece. Con usuario usa PLAIN, que net/smtp solo permite sobre TLS (o localhost): un servidor sin cifrado no recibe la
// contraseña.
func (c MailConfig) SMTPSender() Sender {
	return func(to, subject, body, unsubscribe, hilo string) error {
		// En el sobre SMTP va solo la dirección; en la cabecera, también el nombre (codificado si no es ASCII).
		from, header := c.From, c.From
		if a, err := mail.ParseAddress(c.From); err == nil {
			from, header = a.Address, a.String()
		}
		msg, err := mensaje(c.BaseURL, from, header, to, subject, body, unsubscribe, hilo, time.Now())
		if err != nil {
			return err
		}
		return enviar(c.Addr, c.host(), c.auth(), from, to, msg)
	}
}

// enviar es smtp.SendMail con dos diferencias: tiene plazo (un servidor que no contesta no deja la pasada colgada) y, una vez
// que el servidor aceptó el mensaje, un fallo al despedirse no cuenta como fallo del envío (se reenviaría).
func enviar(addr, host string, auth smtp.Auth, from, to string, msg []byte) error {
	cl, err := conectar(addr, host, auth, plazoMensaje)
	if err != nil {
		return err
	}
	defer cl.Close()
	if err := cl.Mail(from); err != nil {
		return err
	}
	if err := cl.Rcpt(to); err != nil {
		return rechazoDestino(err)
	}
	w, err := cl.Data()
	if err != nil {
		return rechazoMensaje(err)
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return rechazoMensaje(err)
	}
	_ = cl.Quit() // el mensaje ya está aceptado
	return nil
}

// anotar da el contexto con el que se marca un envío ya hecho: aunque el plazo de la pasada venciera mientras salía (o jighub se
// esté apagando), la marca se escribe; sin ella la pasada siguiente lo reenviaría.
func anotar(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
}

// Mailer reparte por correo lo pendiente: lo de seguridad enseguida, a la dirección que regía cuando pasó el hecho, y los
// avisos dirigidos a la persona agrupados en un correo (avisos.go). Lo llama un trabajo periódico de River.
type Mailer struct {
	// Resummarize arma al enviarlo el correo de «Hoy», con lo que la persona lee entonces (resumen.go).
	Resummarize Resummarize
	Q           store.Querier
	Cfg         MailConfig
	Transport   Sender
	Now         func() time.Time
	// Subject nombra el asunto de una conversación («el issue #3») y da su ruta dentro del proyecto («/issues/3»). Lo pone
	// la capa web, que es quien registra los tipos; sin él el correo enlaza a /avisos.
	Subject func(ctx context.Context, kind, key string) (ref, path string)
	// Status es la base de quienes siguen el estado del servicio (estado.go); sin ella no sale nada de eso.
	Status estado.DB

	salida salidaCorreo // fallos seguidos al enviar (salida.go), para avisar de que el correo no sale
	origen *Mailer      // el de una copia: allí se anota lo que diga el envío
}

func (m *Mailer) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// Flush envía lo que toca y devuelve cuántos correos salieron. Con el correo apagado no hace nada (las notificaciones
// siguen en la web). No puede haber dos pasadas a la vez (lo impide el trabajo de la cola). Cada envío se marca en cuanto
// sale: si el proceso cae, lo pendiente sale en la pasada siguiente y solo puede repetirse el correo que el servidor aceptó
// justo antes de la caída. Lo que no cabe en el cupo del día queda pendiente y sale cuando vuelva a haber hueco; a los tres
// días un aviso ya no sale por correo y queda solo en la web.
func (m *Mailer) Flush(ctx context.Context) (int, error) {
	if !m.Cfg.Enabled() || m.Transport == nil {
		return 0, nil
	}
	sent, err := m.flushDirect(ctx)
	if err != nil {
		return sent, err
	}
	security, err := m.Q.ListPendingSecurityEmail(ctx, 2000)
	if err != nil {
		return sent, err
	}
	n, err := m.flushSecurity(ctx, security)
	sent += n
	if err != nil {
		return sent, err
	}
	rows, err := m.Q.ListPendingEmail(ctx, store.ListPendingEmailParams{Ahora: pgtype.Timestamptz{Time: m.now(), Valid: true}, MaxFilas: 2000})
	if err != nil {
		return sent, err
	}
	var rest []store.ListPendingEmailRow
	for _, r := range rows {
		if due(r, m.now()) {
			rest = append(rest, r)
		}
	}
	n, err = m.flushNotices(ctx, rest)
	sent += n
	if err != nil {
		return sent, err
	}
	n, err = m.flushStatus(ctx)
	return sent + n, err
}

// conIdiomaDe es ctx con el idioma de la cuenta de user; si no se puede leer, el de omisión.
func conIdiomaDe(ctx context.Context, q store.Querier, user uuid.UUID) context.Context {
	u, err := q.GetUser(ctx, user)
	if err != nil {
		return ctx
	}
	return idioma.Con(ctx, u.Language)
}

// flushSecurity envía un correo por dirección con sus avisos de seguridad. No dependen de las preferencias ni esperan.
func (m *Mailer) flushSecurity(ctx context.Context, rows []store.ListPendingSecurityEmailRow) (int, error) {
	type dest struct {
		user  uuid.UUID
		email string
	}
	byDest := map[dest][]store.ListPendingSecurityEmailRow{}
	var order []dest
	for _, r := range rows {
		d := dest{r.UserID, r.Email}
		if _, ok := byDest[d]; !ok {
			order = append(order, d)
		}
		byDest[d] = append(byDest[d], r)
	}
	sent := 0
	for _, d := range order {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		list, devolver, err := m.holdSecurity(ctx, d.user, d.email, byDest[d])
		if err != nil {
			return sent, err
		}
		if len(list) == 0 {
			continue // ya se escribió lo suficiente: queda pendiente (y en la web) y sale junto más tarde
		}
		for i := range list { // la misma regla que los demás avisos
			list[i].Title, list[i].Body = tapado.Texto(list[i].Title), tapado.Texto(list[i].Body)
		}
		lang := conIdiomaDe(ctx, m.Q, d.user)
		subject := "jighub: " + list[0].Title
		if len(list) > 1 {
			subject = textos.EnjambreParteAvisosSeguridadN.T(lang, len(list))
		}
		var b strings.Builder
		b.WriteString(textos.EnjambreParteHola.T(lang, list[0].DisplayName) + "\n\n")
		marks := make([]entry, len(list))
		for i, r := range list {
			marks[i] = entry{id: r.ID, since: r.UpdatedAt.Time}
		}
		writeSecurity(lang, &b, m.Cfg.BaseURL, list)
		b.WriteString(textos.EnjambreParteNoSeApagan.T(lang) + "\n")
		err = m.Deliver(ctx, ClassSecurity, d.email, subject, b.String())
		if !tratado(err, list[0].Handle) {
			devolver()
			continue
		}
		if merr := m.markSent(ctx, marks); merr != nil {
			return sent, merr
		}
		if err == nil {
			sent++
		}
	}
	return sent, nil
}

// FarewellHref marca en security_mails el aviso de cuenta borrada. Al darlo por enviado se olvida su dirección
// (MarkSecurityMailSent).
const FarewellHref = "baja"

// flushDirect envía los correos que van a una dirección concreta: los avisos de cambio de correo (a la anterior y a la
// nueva) y los enlaces para confirmar una dirección. No dependen de las preferencias.
func (m *Mailer) flushDirect(ctx context.Context) (int, error) {
	notices, err := m.Q.ListPendingSecurityMails(ctx, 200)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, n := range notices {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		lang := ctx
		if u, err := m.Q.GetUserByHandle(ctx, n.Handle); err == nil {
			lang = idioma.Con(ctx, u.Language)
		}
		body := textos.EnjambreParteHola.T(lang, n.DisplayName) + "\n\n" + n.Subject + " (@" + n.Handle + ").\n" + n.Body + "\n" + m.Cfg.BaseURL + n.Href + "\n"
		if n.Href != quota.StoragePath { // los de espacio que se reintentan (internal/espacio) no son de seguridad
			body += "\n" + textos.EnjambreParteNoSeApagan.T(lang) + "\n"
		}
		if n.Href == FarewellHref { // la cuenta ya no existe: ni saludo ni enlace
			body = n.Body
		}
		devolver, ok, err := m.take(ctx, capKey{key: "correo:cambio:" + n.Handle + ":" + addressKey(n.Address), window: oneDay, max: emailChangePerDay})
		if err != nil {
			return sent, err
		}
		if !ok {
			continue // queda pendiente y en la auditoría de la cuenta
		}
		err = m.Deliver(ctx, ClassSecurity, n.Address, "jighub: "+n.Subject, body)
		if errors.Is(err, ErrDailyLimit) {
			devolver()
			break // quedan pendientes (una semana)
		}
		if !tratado(err, n.Handle) {
			devolver()
			continue
		}
		mark, cancel := anotar(ctx)
		merr := m.Q.MarkSecurityMailSent(mark, n.ID)
		cancel()
		if merr != nil {
			return sent, merr
		}
		if err == nil {
			sent++
		}
	}
	pending, err := m.Q.ListUnsentEmailConfirmations(ctx, 100)
	if err != nil {
		return sent, err
	}
	for _, c := range pending {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		// A una suprimida se le intenta igual: quien pide confirmarla pide probar otra vez, y es su salida.
		if err := m.enEspera(ctx, ClassSecurity, c.Email); errors.Is(err, ErrEspera) {
			continue
		} else if err != nil && !Definitivo(err) {
			return sent, err
		}
		// Va a una dirección que aún no es de nadie: poco por dirección y una parte pequeña del cupo entre todas.
		devolverTope, ok, err := m.take(ctx,
			capKey{key: "correo:confirmar:" + addressKey(c.Email), window: oneDay, max: confirmPerAddressDay},
			capKey{key: "correo:confirmar-todas", window: oneDay, max: max(m.Cfg.DailyLimit/6, 2)})
		if err != nil {
			return sent, err
		}
		if !ok {
			continue
		}
		devolverCupo, err := m.reserve(ctx, ClassSecurity)
		if errors.Is(err, ErrDailyLimit) {
			devolverTope()
			break // quedan pendientes mientras la petición no caduque
		} else if err != nil {
			return sent, err
		}
		devolver := func() { devolverCupo(); devolverTope() }
		// El enlace nace al enviarlo: en la base solo queda su SHA-256. Si el envío falla, la próxima vuelta hace otro.
		token := secret.Random(40)
		n, err := m.Q.SetEmailConfirmationToken(ctx, store.SetEmailConfirmationTokenParams{UserID: c.UserID, Email: c.Email, TokenHash: secret.Hash(token)})
		if err != nil {
			devolver()
			return sent, err
		}
		if n == 0 {
			devolver()
			continue
		}
		lang := conIdiomaDe(ctx, m.Q, c.UserID)
		body := textos.EnjambrePartePidieronDireccion.T(lang, c.Handle) + "\n\n" +
			textos.EnjambreParteParaConfirmarlo.T(lang) + "\n" +
			m.Cfg.BaseURL + "/ajustes/avisos/confirmar?t=" + token + "\n\n" +
			textos.EnjambreParteSiNoLoPediste.T(lang) + "\n"
		serr := m.transmit(ctx, ClassSecurity, c.Email, textos.EnjambreParteConfirmaCorreo.T(lang), body, "", "")
		if serr != nil {
			devolver()
		}
		if !tratado(serr, c.Handle) {
			continue
		}
		mark, cancel := anotar(ctx)
		err = m.Q.MarkEmailConfirmationSent(mark, store.MarkEmailConfirmationSentParams{UserID: c.UserID, TokenHash: secret.Hash(token)})
		cancel()
		if err != nil {
			return sent, err
		}
		if serr == nil {
			sent++
		}
	}
	return sent, nil
}

// due dice si una notificación ya toca por correo. Lo dirigido a la persona, sí; las excepciones de operación, si encendió
// los inmediatos; los resúmenes, cuando pasó la hora o el día desde la última novedad (el de seguidos ya es de toda la semana
// y sale enseguida). La ventana de agrupado se aplica después, por persona.
func due(r store.ListPendingEmailRow, now time.Time) bool {
	switch {
	case r.Kind == string(KindFollowDigest):
		return r.Digest != "nunca"
	case r.Urgency == string(Summary):
		switch r.Digest {
		case "hora":
			return now.Sub(r.UpdatedAt.Time) >= time.Hour
		case "dia":
			return now.Sub(r.UpdatedAt.Time) >= 24*time.Hour
		}
		return false
	case r.Category == CatProject:
		return r.EmailImmediate
	}
	return true
}
