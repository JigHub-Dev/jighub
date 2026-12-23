package accounts

// Borrar una organización vacía (docs/diseno/borrar-organizacion.md). Solo una persona dueña, con su sesión. No se lleva
// proyectos, paquetes ni registros de cobro: si los hay, no se borra. Su nombre queda reservado.

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/miembros"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// orgDeletionBlockers traduce los motivos de orgBlocker a lo que impide borrar.
var orgDeletionBlockers = map[string]string{
	"instalacion": "Es la organización de esta instalación: no se borra.",
	"personal":    "Es un espacio personal: se va al borrar la cuenta.",
	"paquetes":    "Tiene paquetes publicados: bórralos antes.",
	"moderacion":  "La administración la tiene cerrada: no se borra hasta que se levante.",
	"importando":  "Hay una importación o una migración sin terminar. Espera a que acabe o cancélala.",
}

func (s *Service) mayDeleteOrg(ctx context.Context, c Caller, org store.Organization) error {
	if c.Actor.Token != nil || !c.Actor.IsHuman() {
		return forbidden("Una organización la borra una persona con su sesión en la web, no un token ni un agente.")
	}
	return s.must(ctx, c, authz.OrgSettings, authz.OrgRes(org.ID), &org.ID, "org", org.Slug)
}

// orgLeftovers es todo lo que hoy impide borrar org.
func (s *Service) orgLeftovers(ctx context.Context, tx pgx.Tx, q *store.Queries, org store.Organization) ([]string, error) {
	var out []string
	why, err := s.orgBlocker(ctx, q, org, false)
	if err != nil {
		return nil, err
	}
	if msg, ok := orgDeletionBlockers[why]; ok {
		out = append(out, msg)
	}
	var projects int
	var invoices, agents, sponsored, apps, moderated bool
	err = tx.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM projects WHERE org_id = $1),
			EXISTS (SELECT 1 FROM invoices WHERE org_id = $1),
			EXISTS (SELECT 1 FROM users WHERE responsible_org_id = $1 AND disabled_at IS NULL AND deleted_at IS NULL),
			EXISTS (SELECT 1 FROM sponsor_profiles WHERE org_id = $1),
			EXISTS (SELECT 1 FROM oauth_apps WHERE owner_org_id = $1),
			EXISTS (SELECT 1 FROM moderation_actions WHERE organization_id = $1 AND undone_at IS NULL)`, org.ID).
		Scan(&projects, &invoices, &agents, &sponsored, &apps, &moderated)
	if err != nil {
		return nil, err
	}
	if projects > 0 {
		out = append(out, "Todavía tiene proyectos: bórralos o traspásalos antes.")
	}
	paid, err := q.BajaPlanDePago(ctx, org.ID)
	if err != nil {
		return nil, err
	}
	if paid {
		out = append(out, "Tiene un plan de pago activo: cancélalo antes.")
	}
	if invoices {
		out = append(out, "Tiene facturas, que hay que conservar: escribe a quien administra la instalación.")
	}
	if agents {
		out = append(out, "Tiene agentes propios activos: desactívalos antes.")
	}
	if sponsored {
		out = append(out, "Tiene un perfil de patrocinio: ciérralo antes.")
	}
	if apps {
		out = append(out, "Tiene aplicaciones registradas: bórralas antes.")
	}
	if moderated && why != "moderacion" {
		out = append(out, orgDeletionBlockers["moderacion"])
	}
	return out, nil
}

// orgTx es una transacción de la organización con la conexión a mano, para lo que aquí va en SQL.
func (s *Service) orgTx(ctx context.Context, org uuid.UUID, fn func(ctx context.Context, tx pgx.Tx, q *store.Queries) error) error {
	ctx = rls.WithOrg(ctx, org)
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT set_config('jighub.org_id', $1, true)", org.String()); err != nil {
		return err
	}
	in, end := db.WithTx(ctx, tx)
	defer end()
	if err := fn(in, tx, store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// OrgDeletionPreview dice qué impide borrar org; vacío: se puede. Solo para un dueño.
func (s *Service) OrgDeletionPreview(ctx context.Context, c Caller, org store.Organization) ([]string, error) {
	if err := s.mayDeleteOrg(ctx, c, org); err != nil {
		return nil, err
	}
	var out []string
	err := s.orgTx(ctx, org.ID, func(in context.Context, tx pgx.Tx, q *store.Queries) error {
		var err error
		out, err = s.orgLeftovers(in, tx, q, org)
		return err
	})
	return out, err
}

// DeleteOrg borra una organización vacía. typed es su nombre corto escrito por la persona; la web pide además que confirme
// quién es. No hay vuelta atrás.
func (s *Service) DeleteOrg(ctx context.Context, c Caller, org store.Organization, typed string) error {
	if err := s.mayDeleteOrg(ctx, c, org); err != nil {
		return err
	}
	if strings.TrimSpace(typed) != org.Slug {
		return invalid("Para borrarla, escribe su nombre corto exactamente: «%s».", org.Slug)
	}
	err := s.orgTx(ctx, org.ID, func(in context.Context, tx pgx.Tx, q *store.Queries) error {
		if err := LockAccess(in, q, []uuid.UUID{org.ID}, nil, c.Actor.ID); err != nil {
			return err
		}
		// FOR UPDATE frena también a quien esté creando algo dentro: o ya entró y se cuenta, o falla al entrar.
		if _, err := tx.Exec(in, "SELECT 1 FROM organizations WHERE id = $1 FOR UPDATE", org.ID); err != nil {
			return err
		}
		if ok, err := Active(in, q, c.Actor.ID); err != nil {
			return err
		} else if !ok || !authz.New(q).Can(in, c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
			return errStale
		}
		cur, err := q.GetOrg(in, org.ID)
		if err != nil {
			return err
		}
		if cur.Slug != org.Slug {
			return conflict("La organización cambió mientras lo confirmabas. Vuelve a abrir la página.")
		}
		left, err := s.orgLeftovers(in, tx, q, cur)
		if err != nil {
			return err
		}
		if len(left) > 0 {
			return conflict("%s", strings.Join(left, " "))
		}
		// Sus agentes, ya desactivados, pasan a quien borra (tienen que tener responsable) sin ningún token vivo.
		if _, err := tx.Exec(in, `UPDATE api_tokens SET revoked_at = now(), revoked_by = $2
			WHERE revoked_at IS NULL AND user_id IN (SELECT id FROM users WHERE responsible_org_id = $1)`, org.ID, c.Actor.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(in, `UPDATE users SET disabled_at = COALESCE(disabled_at, now()), responsible_user_id = $2, responsible_org_id = NULL
			WHERE responsible_org_id = $1`, org.ID, c.Actor.ID); err != nil {
			return err
		}
		// Lo mismo, y en el mismo orden, que al cerrar la cuenta de su única dueña.
		if err := miembros.Vaciar(in, q, cur.ID); err != nil {
			return err
		}
		if err := q.AddRenamedName(in, store.AddRenamedNameParams{Kind: renamedOrg, Slug: cur.Slug, Subject: cur.ID, RenamedBy: &c.Actor.ID}); err != nil {
			return err
		}
		if err := audit.Write(in, q, audit.Event{OrgID: &cur.ID, Action: audit.OrgDeleted, ResourceKind: "org", ResourceID: cur.Slug, IP: c.IP}.By(c.Actor)); err != nil {
			return err
		}
		_, err = tx.Exec(in, "DELETE FROM organizations WHERE id = $1", cur.ID)
		return err
	})
	if errors.Is(err, errStale) {
		return s.denied(ctx, c, &org.ID, authz.OrgSettings, "org", org.Slug)
	}
	return err
}
