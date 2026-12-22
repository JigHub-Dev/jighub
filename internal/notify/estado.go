package notify

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"jighub/internal/estado"
	"jighub/internal/secret"
)

// El correo de quien sigue el estado del servicio (internal/estado/seguir.go): la confirmación de una dirección y las novedades
// de los incidentes. Lo pide gente sin cuenta, así que gasta el cupo como la actividad, que se frena primero, y las
// confirmaciones tienen además una parte pequeña del cupo del día entre todas.

const (
	statusNewsBatch    = 500
	statusConfirmBatch = 50
	statusWho          = "estado del servicio" // lo que sale en el registro en vez de un usuario
)

// flushStatus envía lo pendiente del estado del servicio. Sin Status o sin la clave de las bajas no hace nada.
func (m *Mailer) flushStatus(ctx context.Context) (int, error) {
	if m.Status == nil || len(m.Cfg.UnsubKey) == 0 {
		return 0, nil
	}
	retired, err := estado.Prune(ctx, m.Status)
	if err != nil || retired {
		return 0, err
	}
	sent, err := m.flushStatusNews(ctx)
	if err != nil {
		return sent, err
	}
	n, err := m.flushStatusConfirm(ctx)
	return sent + n, err
}

func (m *Mailer) statusHost() string {
	if u, err := url.Parse(m.Cfg.BaseURL); err == nil && u.Host != "" {
		return u.Host
	}
	return m.Cfg.BaseURL
}

// flushStatusNews manda un correo por dirección con sus novedades.
func (m *Mailer) flushStatusNews(ctx context.Context) (int, error) {
	pending, err := estado.PendingNews(ctx, m.Status, statusNewsBatch)
	if err != nil {
		return 0, err
	}
	sent := 0
	for from := 0; from < len(pending); {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		to := from + 1
		for to < len(pending) && pending[to].Subscriber == pending[from].Subscriber {
			to++
		}
		list := pending[from:to]
		from = to
		who := list[0].Subscriber
		link := m.Cfg.BaseURL + estado.UnsubscribePath + "?t=" + estado.UnsubscribeToken(m.Cfg.UnsubKey, who)
		subject, body := m.statusNewsMail(list, link)
		err := m.deliver(ctx, ClassActivity, list[0].Email, subject, body, link, "")
		if errors.Is(err, ErrDailyLimit) {
			break // quedan pendientes mientras no envejezcan
		}
		if errors.Is(err, ErrRechazada) {
			mark, cancel := anotar(ctx)
			derr := estado.Unsubscribe(mark, m.Status, who)
			cancel()
			if derr != nil {
				return sent, derr
			}
			continue
		}
		if !tratado(err, statusWho) {
			continue
		}
		ids := make([]int64, len(list))
		for i, n := range list {
			ids[i] = n.UpdateID
		}
		mark, cancel := anotar(ctx)
		derr := estado.Delivered(mark, m.Status, who, ids)
		cancel()
		if derr != nil {
			return sent, derr
		}
		if err == nil {
			sent++
		}
	}
	return sent, nil
}

// statusNewsMail arma el asunto y el texto: solo lo que ya enseña la página pública.
func (m *Mailer) statusNewsMail(list []estado.News, unsubscribe string) (subject, body string) {
	one := true
	for _, n := range list {
		one = one && n.Incident == list[0].Incident
	}
	switch {
	case !one:
		subject = "jighub: novedades del estado del servicio"
	case list[0].Closed:
		subject = "jighub: cerrado el incidente «" + list[0].Title + "»"
	default:
		subject = "jighub: incidente «" + list[0].Title + "»"
	}
	var b strings.Builder
	b.WriteString("Novedades del estado del servicio de " + m.statusHost() + ".\n")
	for _, n := range list {
		state := "abierto"
		if n.Closed {
			state = "cerrado"
		}
		if n.Part != "" {
			state = estado.PartName(n.Part) + ", " + state
		}
		b.WriteString("\n" + n.Title + " (" + state + ")\n" + n.At.UTC().Format("2006-01-02 15:04") + " UTC\n" + n.Body + "\n")
	}
	b.WriteString("\nEstado actual: " + m.Cfg.BaseURL + "/estado-del-servicio\n\n" +
		"Para dejar de recibir estos correos y borrar tu dirección:\n" + unsubscribe + "\n")
	return subject, b.String()
}

// flushStatusConfirm manda los enlaces de confirmación. A una dirección ya apuntada no le manda nada.
func (m *Mailer) flushStatusConfirm(ctx context.Context) (int, error) {
	pending, err := estado.Unsent(ctx, m.Status, statusConfirmBatch)
	if err != nil {
		return 0, err
	}
	sent := 0
	for _, email := range pending {
		if err := ctx.Err(); err != nil {
			return sent, err
		}
		known, err := estado.Subscribed(ctx, m.Status, email)
		if err != nil {
			return sent, err
		}
		if known {
			if err := estado.DropRequest(ctx, m.Status, email); err != nil {
				return sent, err
			}
			continue
		}
		devolver, ok, err := m.take(ctx, capKey{key: "correo:estado-confirmar-todas", window: oneDay, max: max(m.Cfg.DailyLimit/10, 2)})
		if err != nil {
			return sent, err
		}
		if !ok {
			break
		}
		// El enlace nace al enviarlo: en la base solo queda su SHA-256. Si el envío falla, la próxima vuelta hace otro.
		token := secret.Random(40)
		if err := estado.SetLink(ctx, m.Status, email, token); err != nil {
			devolver()
			return sent, err
		}
		body := "Alguien pidió recibir en esta dirección los incidentes del servicio de " + m.statusHost() + ".\n\n" +
			"Para confirmarlo abre este enlace y pulsa el botón (vale un día):\n" +
			m.Cfg.BaseURL + estado.ConfirmPath + "?t=" + token + "\n\n" +
			"Si no lo pediste, no hagas nada: sin confirmar no recibirás nada más y la dirección se borra.\n"
		serr := m.deliver(ctx, ClassActivity, email, "jighub: confirma que quieres los avisos del servicio", body, "", "")
		if errors.Is(serr, ErrDailyLimit) {
			devolver()
			break
		}
		if !tratado(serr, statusWho) {
			devolver()
			continue
		}
		mark, cancel := anotar(ctx)
		if serr != nil { // la dirección no admite correo
			devolver()
			err = estado.DropRequest(mark, m.Status, email)
		} else {
			sent++
			err = estado.MarkSent(mark, m.Status, email)
		}
		cancel()
		if err != nil {
			return sent, err
		}
	}
	return sent, nil
}
