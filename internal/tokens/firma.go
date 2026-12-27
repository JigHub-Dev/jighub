package tokens

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/rls"
)

// Todo token hacia jigd se firma en Keyring.Mint, y Mint comprueba en la base quién responde por él antes de firmar. Así un
// emisor nuevo no se escapa: si no dice quién responde por un agente de organización, no obtiene firma.

// ErrNobody: hoy no hay nadie que responda por ese token.
var ErrNobody = errors.New("nadie responde hoy por este token") // idioma: no: lo leen la API o los registros

// vouched comprueba a quien responde por el token. backer es la persona que responde además del titular (quien emitió el token
// largo, aprobó la sesión de máquina o confirmó la política de CI); uuid.Nil si no hay, y solo vale para quien no la necesita.
func (k *Keyring) vouched(ctx context.Context, c Claims, backer uuid.UUID) error {
	if c.UID == "" && c.Kind != "runner" && c.Sub == "jighub" && c.ClientID == "jighub-server" && c.Human == "" && c.Responsible == "" {
		return nil // la identidad de servicio de jighub no es de ninguna cuenta
	}
	ctx = rls.Maintenance(ctx, "firmar hacia jigd: quién responde por el token") // idioma: no: motivo para los registros
	var err error
	if c.Kind == "runner" {
		err = k.vouchedRunner(ctx, c)
	} else {
		err = k.vouchedAccount(ctx, c, backer)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNobody
	}
	return err
}

func (k *Keyring) vouchedAccount(ctx context.Context, c Claims, backer uuid.UUID) error {
	id, err := uuid.Parse(c.UID)
	if err != nil {
		return ErrNobody
	}
	u, err := k.q.GetUser(ctx, id)
	if err != nil {
		return err
	}
	if u.DisabledAt.Valid || c.Sub != u.Handle || c.Kind != u.Kind {
		return ErrNobody
	}
	actor := authz.ActorOf(u)
	if u.Kind == "agent" && u.ResponsibleOrgID != nil {
		actor = actor.WithToken(authz.TokenScope{Issuer: &backer}) // no hay persona detrás: tiene que poder quien lo pidió
	}
	ok, err := authz.New(k.q).Usable(ctx, actor)
	if err == nil && !ok {
		return ErrNobody
	}
	return err
}

func (k *Keyring) vouchedRunner(ctx context.Context, c Claims) error {
	raw, _ := strings.CutPrefix(c.Sub, "runner:")
	id, err := uuid.Parse(raw)
	if err != nil {
		return ErrNobody
	}
	r, err := k.q.GetRunner(ctx, id)
	if err != nil {
		return err
	}
	responsible, err := OrgResponsible(ctx, k.q, r.OrgID)
	if err != nil {
		return err
	}
	if r.RevokedAt.Valid || c.UID != "" || c.Responsible != responsible || c.HumanID != r.OwnerUserID.String() {
		return ErrNobody
	}
	owner, err := k.q.GetUser(ctx, r.OwnerUserID)
	if err != nil {
		return err
	}
	if owner.DisabledAt.Valid || c.Human != owner.Handle {
		return ErrNobody
	}
	return nil
}
