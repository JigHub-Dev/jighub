package accounts

import (
	"context"
	"errors"
	"net/mail"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/secret"
	"jighub/internal/store"
)

// La dirección de correo de avisos es la única que una persona cambia a mano (la de la cuenta, users.email, viene de su
// proveedor de entrada o del directorio). Cambiarla avisa a la anterior y no vale hasta confirmar desde la nueva.

// EmailConfirmationTTL es lo que vale el enlace para confirmar una dirección.
const EmailConfirmationTTL = 24 * time.Hour

// emailChangesPerDay es el tope que aplica UpsertEmailConfirmation (avisos_robo.sql).
const emailChangesPerDay = 3

// NoticeEmailResult dice qué pasó con una dirección nueva.
type NoticeEmailResult int

const (
	NoticeEmailSame    NoticeEmailResult = iota // no cambiaba nada
	NoticeEmailApplied                          // ya rige: se quitó o es la verificada de la cuenta
	NoticeEmailPending                          // espera la confirmación desde la dirección nueva
)

const errEmailLink = "Ese enlace ya no sirve: vale un día y una sola vez. Si todavía quieres la dirección nueva, vuelve a pedirla."

// NoticeEmail devuelve la dirección de avisos en vigor ("" si no hay).
func (s *Service) NoticeEmail(ctx context.Context, c Caller) (string, error) {
	return noticeEmail(ctx, s.q, c)
}

func noticeEmail(ctx context.Context, q *store.Queries, c Caller) (string, error) {
	pr, err := q.GetPrefs(ctx, c.Actor.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return pr.Email, err
}

// PendingNoticeEmail devuelve la dirección que espera confirmación ("" si no hay ninguna).
func (s *Service) PendingNoticeEmail(ctx context.Context, c Caller) (string, error) {
	p, err := s.q.GetPendingEmailConfirmation(ctx, c.Actor.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return p.Email, err
}

// ChangeNoticeEmail pide cambiar la dirección de avisos. Quitarla, o poner la verificada de la cuenta, rige enseguida;
// cualquier otra espera a que se confirme desde ella, y sin correo saliente (mailOn) no se puede pedir.
func (s *Service) ChangeNoticeEmail(ctx context.Context, c Caller, email string, mailOn bool) (NoticeEmailResult, error) {
	res := NoticeEmailSame
	err := s.tx(ctx, nil, func(q *store.Queries) error {
		u, err := q.GetUser(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		cur, err := noticeEmail(ctx, q, c)
		if err != nil {
			return err
		}
		if strings.EqualFold(email, cur) {
			return nil
		}
		account := ""
		if u.Email != nil {
			account = *u.Email
		}
		if email == "" || strings.EqualFold(email, account) {
			res = NoticeEmailApplied
			return applyNoticeEmail(ctx, q, c, u, cur, email, originSettings)
		}
		if !mailOn {
			return invalid("Este servidor no tiene el correo configurado, así que no se puede confirmar esa dirección. No la cambiamos. Quien administra la instalación puede cambiarla por ti.")
		}
		res = NoticeEmailPending
		if p, err := q.GetPendingEmailConfirmation(ctx, u.ID); err == nil && strings.EqualFold(p.Email, email) {
			return nil // ya está pedida: ni otro enlace ni otro aviso
		} else if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		n, err := q.UpsertEmailConfirmation(ctx, store.UpsertEmailConfirmationParams{UserID: u.ID, Email: email, ExpiresAt: pgtype.Timestamptz{Time: s.now().Add(EmailConfirmationTTL), Valid: true}})
		if err != nil {
			return err
		}
		if n == 0 {
			since, err := q.GetEmailConfirmationWindow(ctx, u.ID)
			if err != nil {
				return err
			}
			return dayLimit(since.Time, s.now(), "Llegaste al máximo de %d cambios de dirección en 24 horas.", emailChangesPerDay)
		}
		// La dirección nueva recibe el enlace; la anterior y la de la cuenta, el aviso.
		ev := audit.Event{Action: audit.AccountEmailChangeRequested, IP: c.IP, Detail: map[string]any{"nueva": notify.MaskEmail(email)}}.By(c.Actor)
		return notify.RecordEmailChange(ctx, q, ev, u.ID, u.Handle, cur, account)
	})
	return res, err
}

// AdminSetNoticeEmail cambia la dirección de avisos de una persona por orden del administrador de la instalación. Rige
// enseguida, también sin correo saliente (es la salida cuando no se puede confirmar), y avisa a la anterior, a la nueva y
// a la de la cuenta. Quien llama ya exigió «confirma que eres tú». changed dice si había algo que cambiar.
func (s *Service) AdminSetNoticeEmail(ctx context.Context, c Caller, handle, email string) (target store.User, changed bool, err error) {
	if err := s.mustAdmin(ctx, c, "cuentas"); err != nil {
		return store.User{}, false, err
	}
	if target, err = s.userByHandle(ctx, handle); err != nil {
		return target, false, err
	}
	if target.Kind != "person" {
		return target, false, invalid("Los agentes no reciben avisos por correo.")
	}
	if email = strings.TrimSpace(email); email != "" {
		a, perr := mail.ParseAddress(email)
		if perr != nil || len(a.Address) > 254 {
			return target, false, invalid("Ese correo no parece válido.")
		}
		email = a.Address
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		cur, err := noticeEmail(ctx, q, Caller{Actor: authz.ActorOf(target)})
		if err != nil || strings.EqualFold(cur, email) {
			return err
		}
		changed = true
		return applyNoticeEmail(ctx, q, c, target, cur, email, originAdmin)
	})
	return target, changed, err
}

// De dónde salió un cambio de dirección (detalle «origen» de la auditoría; notify.SecurityText lo redacta).
const (
	originSettings = "ajustes"
	originAdmin    = "administrador"
)

// applyNoticeEmail pone la dirección en vigor, descarta lo pendiente y avisa a la anterior, a la nueva y a la de la cuenta.
func applyNoticeEmail(ctx context.Context, q *store.Queries, c Caller, u store.User, prev, next, origin string) error {
	if err := q.DeleteRecoveryEmailCodesOfUser(ctx, u.ID); err != nil { // con las direcciones de antes
		return err
	}
	if err := q.SetNoticeEmail(ctx, store.SetNoticeEmailParams{UserID: u.ID, Email: next}); err != nil {
		return err
	}
	if _, err := q.CloseEmailConfirmation(ctx, u.ID); err != nil {
		return err
	}
	if next != "" {
		if err := q.ReplaceAccountEmail(ctx, store.ReplaceAccountEmailParams{UserID: u.ID, Email: strings.ToLower(next)}); err != nil {
			return err
		}
	}
	account := ""
	if u.Email != nil {
		account = *u.Email
	}
	detail := map[string]any{"origen": origin, "nueva": notify.MaskEmail(next)}
	if origin == originAdmin {
		detail["por"] = c.Actor.Handle
	}
	ev := audit.Event{Action: audit.AccountEmailChanged, IP: c.IP, Detail: detail}.By(c.Actor)
	return notify.RecordEmailChange(ctx, q, ev, u.ID, u.Handle, prev, next, account)
}

// CheckEmailToken devuelve la dirección que confirmaría el enlace, sin gastarlo.
func (s *Service) CheckEmailToken(ctx context.Context, c Caller, token string) (string, error) {
	email, err := s.q.PeekEmailConfirmation(ctx, store.PeekEmailConfirmationParams{UserID: c.Actor.ID, TokenHash: secret.Hash(token)})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", notFound(errEmailLink)
	}
	return email, err
}

// ConfirmNoticeEmail gasta el enlace y pone en vigor la dirección. Solo la cuenta que lo pidió, con su sesión.
func (s *Service) ConfirmNoticeEmail(ctx context.Context, c Caller, token string) error {
	return s.tx(ctx, nil, func(q *store.Queries) error {
		email, err := q.TakeEmailConfirmation(ctx, store.TakeEmailConfirmationParams{UserID: c.Actor.ID, TokenHash: secret.Hash(token)})
		if errors.Is(err, pgx.ErrNoRows) {
			return notFound(errEmailLink)
		}
		if err != nil {
			return err
		}
		u, err := q.GetUser(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		cur, err := noticeEmail(ctx, q, c)
		if err != nil {
			return err
		}
		return applyNoticeEmail(ctx, q, c, u, cur, email, originSettings)
	})
}

// CancelNoticeEmail descarta el cambio pendiente: su enlace deja de servir.
func (s *Service) CancelNoticeEmail(ctx context.Context, c Caller) error {
	return s.tx(ctx, nil, func(q *store.Queries) error {
		n, err := q.CloseEmailConfirmation(ctx, c.Actor.ID)
		if err != nil {
			return err
		}
		if n == 0 {
			return notFound("No hay ningún cambio de dirección pendiente.")
		}
		return audit.Write(ctx, q, audit.Event{Action: audit.AccountEmailChangeCancelled, ResourceKind: "user", ResourceID: c.Actor.Handle, IP: c.IP}.By(c.Actor))
	})
}
