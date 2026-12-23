package espacio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/notify"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// Avisos de espacio: a cada dueño al 80 % (correo de actividad) y al 95 % (clase de seguridad: aplazarlo llega tarde); a la
// administración, al 80 y al 95 % del tope de la instalación, del disco real y de los proyectos que admite jigd. Uno por
// escalón, en «Para mirar» y por correo; se rearma al bajar. Nunca se borra nada.
const (
	warnAt          = 80
	urgentAt        = 95
	installWarnAt   = 80
	installUrgentAt = 95
	// rearm es cuánto hay que bajar de un escalón para volver a avisar al cruzarlo.
	rearm = 3
)

// Los asuntos de los avisos a la administración en «Para mirar».
const (
	installSubject  = "espacio:instalacion"
	diskSubject     = "espacio:disco"
	projectsSubject = "espacio:proyectos"
)

// notice es lo que puede acabar en aviso: a quién se le lleva la cuenta, cuánto va y qué se le diría.
type notice struct {
	key          store.GetStorageAlertParams
	subject      string
	percent      int
	warn, urgent int
	href         string
	noMail       bool // queda en «Para mirar», sin correo
	message      func(context.Context, *store.Queries) ([]store.ListStorageRecipientsRow, string, string, error)
}

func (n notice) level() int {
	switch {
	case n.percent >= n.urgent:
		return n.urgent
	case n.percent >= n.warn:
		return n.warn
	}
	return 0
}

// alert compara el uso de un dueño con el último escalón avisado y avisa si subió.
func (s *Service) alert(ctx context.Context, st State) error {
	return s.escalate(ctx, notice{key: store.GetStorageAlertParams{OwnerKind: st.Owner.Kind(), OwnerID: st.Owner.ID},
		subject: "espacio:" + st.Owner.key(), percent: st.Percent(), warn: warnAt, urgent: urgentAt, href: quota.StoragePath,
		message: func(ctx context.Context, q *store.Queries) ([]store.ListStorageRecipientsRow, string, string, error) {
			return s.message(ctx, q, st)
		}})
}

// alertAdmins son los avisos que van a quien administra. El fallo de uno no tapa a los demás.
func (s *Service) alertAdmins(ctx context.Context) error {
	return errors.Join(s.alertInstallation(ctx), s.alertDisk(ctx), s.alertProjects(ctx))
}

// adminNotice arma el aviso a la administración de title y body.
func (s *Service) adminNotice(title, body string) func(context.Context, *store.Queries) ([]store.ListStorageRecipientsRow, string, string, error) {
	return func(ctx context.Context, q *store.Queries) ([]store.ListStorageRecipientsRow, string, string, error) {
		ids, err := q.ListInstanceAdminIDs(ctx)
		if err != nil {
			return nil, "", "", err
		}
		who, err := q.ListStorageRecipients(ctx, ids)
		return who, title, body, err
	}
}

// alertDisk avisa del disco de verdad, que puede llenarse antes que el tope: la base, los diarios y los respaldos también
// ocupan. Se guarda como la cuenta de una persona que no existe.
func (s *Service) alertDisk(ctx context.Context) error {
	if s.DiskUsed == nil {
		return nil
	}
	pct, err := s.DiskUsed()
	if err != nil {
		return fmt.Errorf("medir el disco: %w", err)
	}
	title := fmt.Sprintf("El disco del servidor está al %d %%", pct)
	body := fmt.Sprintf("El disco donde jighub guarda sus datos está al %d %%. Amplíalo o libera espacio antes de que se llene. Nada se borra solo.", pct)
	n := notice{key: store.GetStorageAlertParams{OwnerKind: "persona", OwnerID: uuid.Nil}, subject: diskSubject,
		percent: pct, warn: installWarnAt, urgent: installUrgentAt, href: "/admin", message: s.adminNotice(title, body)}
	if s.DiskPolicy != nil {
		only, mail, muted, err := s.DiskPolicy(ctx)
		// Silenciado no se anota nada: al acabar el silencio avisa como si fuera la primera vez.
		if err != nil || muted {
			return err
		}
		n.noMail = !mail
		if len(only) > 0 {
			n.message = func(ctx context.Context, q *store.Queries) ([]store.ListStorageRecipientsRow, string, string, error) {
				who, err := q.ListStorageRecipients(ctx, only)
				return who, title, body, err
			}
		}
	}
	return s.escalate(ctx, n)
}

// alertProjects avisa antes de gastar los proyectos que jigd admite a la identidad de jighub, que son para todas las cuentas.
func (s *Service) alertProjects(ctx context.Context) error {
	if s.MaxProjects <= 0 {
		return nil
	}
	var n int
	if err := s.pool.QueryRow(ctx, "SELECT count(*) FROM projects").Scan(&n); err != nil {
		return err
	}
	pct := n * 100 / s.MaxProjects
	return s.escalate(ctx, notice{key: store.GetStorageAlertParams{OwnerKind: "persona", OwnerID: uuid.Max}, subject: projectsSubject,
		percent: pct, warn: installWarnAt, urgent: installUrgentAt, href: "/admin",
		message: s.adminNotice(fmt.Sprintf("Los proyectos de la instalación van al %d %% del máximo", pct),
			fmt.Sprintf("Hay %d proyectos de %d que admite jig a esta instalación. Al llegar, nadie puede crear, importar ni derivar "+
				"otro. Sube `projects_per_identity` y `projects_total` en jigd.toml (cada proyecto cuesta memoria en jigd) o borra los que sobren.", n, s.MaxProjects))})
}

// alertInstallation avisa a quien administra cuando todo el contenido junto se acerca al tope de la instalación. La cuenta se
// guarda como la de una organización que no existe (uuid.Nil), así no se repite cada vuelta ni tras reiniciar.
func (s *Service) alertInstallation(ctx context.Context) error {
	if s.Total <= 0 {
		return nil
	}
	st := State{Orgs: []uuid.UUID{}}
	if err := s.loadInstallation(ctx, store.New(s.pool), &st); err != nil {
		return err
	}
	used := st.installationUsed()
	pct := int(float64(used) * 100 / float64(s.Total))
	return s.escalate(ctx, notice{key: store.GetStorageAlertParams{OwnerKind: "org", OwnerID: uuid.Nil}, subject: installSubject,
		percent: pct, warn: installWarnAt, urgent: installUrgentAt, href: "/admin",
		message: s.adminNotice(fmt.Sprintf("El almacenamiento de la instalación está al %d %%", pct),
			fmt.Sprintf("El contenido guardado (código, historial, adjuntos, propuestas y copias de proyectos borrados) ocupa %s de %s "+
				"(JIGHUB_STORAGE_TOTAL_MB). Al llegar, no entra nada nuevo de nadie, salvo borrados y arreglos pequeños. Amplía el disco y sube ese tope, o libera espacio. Nada se borra solo.",
				quota.Size(used), quota.Size(s.Total)))})
}

// escalate compara n con el último escalón avisado y avisa si subió.
func (s *Service) escalate(ctx context.Context, n notice) error {
	q := store.New(s.pool)
	key := n.key
	prev, err := q.GetStorageAlert(ctx, key)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	save := func(lvl int32, mailed bool) error {
		return q.SaveStorageAlert(ctx, store.SaveStorageAlertParams{OwnerKind: key.OwnerKind, OwnerID: key.OwnerID, Level: lvl, Mailed: mailed})
	}
	now, pct := int32(n.level()), n.percent
	subject := n.subject
	switch {
	case now > prev.Level:
		if err := q.CloseStorageNotices(ctx, subject); err != nil {
			return err
		}
	case now < prev.Level && pct < int(prev.Level)-rearm:
		if now == 0 {
			if err := q.CloseStorageNotices(ctx, subject); err != nil {
				return err
			}
		}
		return save(now, true)
	case prev.Level == 0 || prev.Mailed:
		return nil
	}
	who, title, body, err := n.message(ctx, q)
	if err != nil {
		return err
	}
	if now > prev.Level {
		for _, u := range who {
			row, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u.ID, Kind: string(notify.KindStorage), Urgency: string(notify.Immediate),
				Subject: subject, Title: title, Body: body, Href: n.href, Detail: []byte("{}")})
			if err != nil {
				return err
			}
			// El correo lo manda este aviso, no la pasada de «Para mirar».
			if err := q.MarkEmailed(ctx, store.MarkEmailedParams{ID: row.ID, Seen: row.UpdatedAt}); err != nil {
				return err
			}
		}
		prev.Level = now
		if err := save(prev.Level, false); err != nil {
			return err
		}
	}
	class := notify.ClassActivity
	if int(prev.Level) >= n.urgent {
		class = notify.ClassSecurity
	}
	if s.Mail == nil || n.noMail {
		return save(prev.Level, true)
	}
	sent, pending := 0, 0
	var failed []store.ListStorageRecipientsRow
	var broke error
	for _, u := range who {
		if u.Email == "" {
			continue
		}
		text := "Hola " + u.DisplayName + ",\n\n" + body + "\n\n" + s.BaseURL + n.href + "\n"
		switch err := s.Mail.Deliver(ctx, class, u.Email, "jighub: "+title, text); {
		case errors.Is(err, notify.ErrMailOff), notify.Definitivo(err):
		case err != nil:
			pending++
			failed = append(failed, u)
			if !errors.Is(err, notify.ErrDailyLimit) && !errors.Is(err, notify.ErrEspera) {
				broke = fmt.Errorf("el aviso de espacio no salió: %w", err)
				slog.ErrorContext(ctx, "espacio: no se pudo enviar el aviso", "usuario", u.Handle, "error", err)
			}
		default:
			sent++
		}
	}
	// Con alguno enviado se da por hecho, para no repetírselo cada vuelta a quien ya lo tiene; lo de los demás queda en la cola
	// de correos, que lo reintenta.
	if sent > 0 {
		for _, u := range failed {
			if err := q.InsertSecurityMail(ctx, store.InsertSecurityMailParams{UserID: u.ID, Address: u.Email, Subject: title, Body: body, Href: n.href}); err != nil {
				return err
			}
		}
	}
	if sent == 0 && broke != nil { // no salió a nadie: la vuelta falla, se reintenta y, si sigue, avisa
		return errors.Join(save(prev.Level, false), broke)
	}
	return save(prev.Level, pending == 0 || sent > 0)
}

// message dice a quién avisar (la persona, o los dueños de la organización) y con qué texto.
func (s *Service) message(ctx context.Context, q *store.Queries, st State) ([]store.ListStorageRecipientsRow, string, string, error) {
	ids := []uuid.UUID{st.Owner.ID}
	what := "Tu espacio"
	if !st.Owner.Person {
		var err error
		if ids, err = q.ListOrgOwnerIDs(ctx, st.Owner.ID); err != nil {
			return nil, "", "", err
		}
		org, err := q.GetOrg(ctx, st.Owner.ID)
		if err != nil {
			return nil, "", "", err
		}
		what = "El espacio de " + org.Slug
	}
	who, err := q.ListStorageRecipients(ctx, ids)
	if err != nil {
		return nil, "", "", err
	}
	title := fmt.Sprintf("%s está al %d %%", what, st.Percent())
	body := fmt.Sprintf("Ocupa %s de %s entre código, historial y adjuntos. En el tope no entran cambios ni adjuntos nuevos; se puede leer, descargar y borrar. Nada se borra solo.",
		quota.Size(st.Used()), quota.Size(*orZero(st.Limit)))
	if note := UploadsNote(st.Uploads()); note != "" {
		body += " " + note + " " + UploadsRule
	}
	return who, title, body, nil
}

func orZero(n *int64) *int64 {
	if n == nil {
		return new(int64)
	}
	return n
}
