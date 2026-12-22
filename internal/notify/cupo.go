package notify

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/store"
)

// Cupo diario de correo (JIGHUB_MAIL_DAILY_LIMIT): el proveedor admite pocos envíos al día, así que jighub se frena solo. Se cuenta
// en la base, por día UTC, porque puede haber dos procesos a la vez.

// Class dice de qué clase es un correo y, con eso, cuánto del cupo del día puede usar.
type Class int

const (
	ClassActivity  Class = iota // menciones, resúmenes y demás actividad: se frena primero
	ClassInvite                 // invitaciones
	ClassSecurity               // avisos de seguridad y confirmación de una dirección
	ClassCode                   // códigos de recuperación repetidos y avisos del cupo: caducan en minutos, no se pueden aplazar
	ClassSignup                 // códigos de alta: no tocan lo último del cupo, que es para quien perdió el acceso
	ClassCodeFirst              // los primeros códigos del día de una cuenta que existe: lo último del cupo es suyo
)

// share es hasta qué tanto por ciento del cupo del día puede ir gastado para que cada clase aún envíe: lo que queda por encima es
// de las clases de arriba. La actividad (los avisos) no va aquí: su margen se configura (MailConfig.Reserve).
var share = map[Class]int{ClassInvite: 80, ClassSecurity: 85, ClassCode: 90, ClassSignup: 85, ClassCodeFirst: 100}

// ceiling es cuántos envíos puede llevar el día para que aún salga uno de esa clase. Los avisos nunca pasan del tope menos la
// reserva: esos envíos son siempre para altas, recuperación y seguridad.
func (m *Mailer) ceiling(class Class) int {
	if class == ClassActivity {
		return max(m.Cfg.DailyLimit-m.Cfg.Reserve, 0)
	}
	return m.Cfg.DailyLimit * share[class] / 100
}

// avisoAl es el tanto por ciento gastado con el que se avisa a la administración.
const avisoAl = 80

var (
	// ErrDailyLimit es un correo que hoy no cabe en el cupo. Quien tenga cola lo deja pendiente; quien envíe algo que caduca se lo
	// dice a la persona.
	ErrDailyLimit = errors.New("notify: el cupo diario de correo no admite este envío")
	// ErrMailOff es que no hay con qué enviar.
	ErrMailOff = errors.New("notify: el correo está apagado")
)

// Deliver es la forma de enviar un correo: cuenta contra el cupo del día según su clase. No encola ni reintenta.
func (m *Mailer) Deliver(ctx context.Context, class Class, to, subject, body string) error {
	return m.deliver(ctx, class, to, subject, body, "", "")
}

func (m *Mailer) deliver(ctx context.Context, class Class, to, subject, body, unsubscribe, hilo string) error {
	if !m.Cfg.Enabled() || m.Transport == nil {
		return ErrMailOff
	}
	if err := m.enEspera(ctx, class, to); err != nil {
		return err
	}
	devolver, err := m.reserve(ctx, class)
	if err != nil {
		if errors.Is(err, ErrDailyLimit) && (class == ClassCode || class == ClassCodeFirst) {
			slog.Warn("correo: un código no cabe en el cupo del día; no se envía", "tope", m.Cfg.DailyLimit)
		}
		return err
	}
	if err := m.transmit(ctx, class, to, subject, body, unsubscribe, hilo); err != nil {
		devolver()
		return err
	}
	return nil
}

// reserve aparta un envío del cupo de hoy y da cómo devolverlo si no llega a salir.
func (m *Mailer) reserve(ctx context.Context, class Class) (func(), error) {
	limit := m.Cfg.DailyLimit
	if limit <= 0 {
		return func() {}, nil
	}
	day := pgtype.Date{Time: m.now().UTC(), Valid: true}
	if ceiling := m.ceiling(class); ceiling > 0 {
		sent, err := m.Q.TakeMailSlot(ctx, store.TakeMailSlotParams{Day: day, Ceiling: int32(ceiling)})
		switch {
		case err == nil:
			if int(sent)*100 >= limit*avisoAl {
				m.warnAdmins(ctx, day)
			}
			return func() {
				back, cancel := anotar(ctx)
				defer cancel()
				if err := m.Q.ReturnMailSlot(back, day); err != nil {
					slog.Warn("correo: no se pudo devolver un envío al cupo", "error", err)
				}
			}, nil
		case !errors.Is(err, pgx.ErrNoRows):
			return nil, fmt.Errorf("notify: cupo de correo: %w", err)
		}
	}
	m.warnAdmins(ctx, day)
	return nil, ErrDailyLimit
}

// warnAdmins avisa, una vez al día, de que el cupo se acaba o ya está aplazando correo. El aviso sale con el cupo de los códigos.
func (m *Mailer) warnAdmins(ctx context.Context, day pgtype.Date) {
	if n, err := m.Q.ClaimMailWarning(ctx, day); err != nil || n == 0 {
		return
	}
	slog.Warn("correo: el cupo del día se está acabando", "tope", m.Cfg.DailyLimit, "día", day.Time.Format(time.DateOnly))
	admins, err := m.Q.ListInstanceAdminMails(ctx)
	if err != nil {
		slog.Warn("correo: no se pudo avisar a la administración", "error", err)
		return
	}
	body := fmt.Sprintf("El correo de hoy (UTC) está cerca del tope de %d envíos (JIGHUB_MAIL_DAILY_LIMIT), o ya lo ha alcanzado "+
		"para alguna clase.\n\nSe aplazan primero los avisos (desde los %d envíos del día; JIGHUB_MAIL_RESERVE guarda %d para altas, "+
		"recuperación y seguridad), luego las invitaciones (%d %%) y los avisos de seguridad (%d %%); las altas se paran con estos "+
		"y lo último es para que quien ya tiene cuenta recupere el acceso. Un aviso aplazado sale cuando vuelva a haber cupo y, pasados tres días, queda solo en la web.\n",
		m.Cfg.DailyLimit, m.ceiling(ClassActivity), m.Cfg.Reserve, share[ClassInvite], share[ClassSecurity])
	host := m.Cfg.BaseURL
	if u, err := url.Parse(host); err == nil && u.Host != "" {
		host = u.Host
	}
	for _, a := range admins {
		if gone, err := m.Q.IsMailSuppressed(ctx, strings.ToLower(a)); err == nil && gone {
			continue
		}
		if err := m.Deliver(ctx, ClassCode, a, "jighub: el cupo de correo de hoy se está acabando en "+host, body); err != nil {
			slog.Warn("correo: no se pudo avisar a la administración", "error", err)
		}
	}
}
