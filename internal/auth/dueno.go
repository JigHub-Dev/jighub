package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// CreateOwner crea al dueño (administrador de la instalación) desde la terminal del servidor, sin passkey: entra con un
// enlace de recuperación y la registra después. Es para instalaciones expuestas a internet, donde dejar abierto /registro
// hasta que llegue la persona dueña permitiría que otra se adelantara. Con algún usuario ya creado devuelve ErrSetupClosed.
//
// En la misma transacción queda como `owner` de la organización de la instalación. org es la que registra el servidor al
// arrancar (web.New); si la orden corre antes del primer arranque, se crea aquí.
func (s *Service) CreateOwner(ctx context.Context, handle, displayName string, org store.UpsertOrgParams) (store.User, error) {
	// Una orden que se va a rechazar no crea nada (insertOwner lo vuelve a mirar, ya con el cerrojo).
	if open, err := s.SetupOpen(ctx); err != nil {
		return store.User{}, err
	} else if !open {
		return store.User{}, ErrSetupClosed
	}
	// Antes de mirar el nombre: así el usuario no puede quedarse con el de la organización.
	home, err := s.q.UpsertOrg(ctx, org)
	if err != nil {
		return store.User{}, err
	}
	handle = strings.ToLower(strings.TrimSpace(handle))
	if err := accounts.CheckNewHandle(ctx, s.q, handle); err != nil {
		return store.User{}, err
	}
	if displayName = strings.TrimSpace(displayName); displayName == "" {
		displayName = handle
	}
	if err := accounts.CheckAccountName(ctx, s.q, displayName, handle); err != nil {
		return store.User{}, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.User{}, err
	}
	defer tx.Rollback(ctx)
	qtx := store.New(tx)
	user, err := insertOwner(ctx, tx, qtx, uuid.New(), handle, displayName)
	if err != nil {
		return store.User{}, err
	}
	if err := addTerminalOwner(ctx, qtx, home.ID, user); err != nil {
		return store.User{}, err
	}
	return user, tx.Commit(ctx)
}

// RepairOwner mete en la organización de la instalación a quien la administra y no figura en ella (las cuentas que creó
// `crear-dueno` antes de que las dejara dentro). Sin handle es la primera cuenta, la misma que recibe el enlace de
// recuperación; en ese caso no añade a nadie si la organización ya tiene dueña: la segunda se nombra por su usuario.
// Devuelve el rol con el que queda y si se añadió ahora: a quien ya era miembro no se le toca.
// La organización tiene que existir: con otra configuración que la del servidor no se crea una de más.
func (s *Service) RepairOwner(ctx context.Context, handle, orgSlug string) (user store.User, role string, added bool, err error) {
	handle = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(handle)), "@")
	named := handle != ""
	if !named {
		user, err = s.q.FirstOwner(ctx)
	} else {
		user, err = s.q.GetUserByHandle(ctx, handle)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, "", false, errors.New("no existe esa cuenta") // idioma: no
	}
	if err != nil {
		return store.User{}, "", false, err
	}
	if user.Kind != "person" || user.DisabledAt.Valid || !user.IsInstanceAdmin {
		return store.User{}, "", false, fmt.Errorf("@%s no es una persona activa que administre la instalación", user.Handle) // idioma: no
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, "", false, fmt.Errorf("no existe la organización «%s»: corre la orden con la misma configuración que el servidor (JIGHUB_ORG_SLUG)", orgSlug) // idioma: no
	}
	if err != nil {
		return store.User{}, "", false, err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return store.User{}, "", false, err
	}
	defer tx.Rollback(ctx)
	qtx := store.New(tx)
	member := store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: user.ID}
	role, err = qtx.GetOrgMemberRole(ctx, member)
	if err == nil {
		return user, role, false, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return store.User{}, "", false, err
	}
	if !named {
		if n, err := qtx.CountOrgOwners(ctx, org.ID); err != nil {
			return store.User{}, "", false, err
		} else if n > 0 {
			return store.User{}, "", false, fmt.Errorf("«%s» ya tiene dueña y no se añade otra sin pedirlo: si @%s también debe serlo, corre «jighub admin reparar-dueno %s»", orgSlug, user.Handle, user.Handle) // idioma: no
		}
	}
	role = string(authz.RoleOwner)
	if err := addTerminalOwner(ctx, qtx, org.ID, user); err != nil {
		return store.User{}, "", false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return store.User{}, "", false, err
	}
	return user, role, true, nil
}

// addTerminalOwner deja a user como `owner` de org y lo anota en la auditoría, en la transacción de qtx.
func addTerminalOwner(ctx context.Context, qtx *store.Queries, org uuid.UUID, user store.User) error {
	role := string(authz.RoleOwner)
	if err := qtx.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org, UserID: user.ID, Role: role}); err != nil {
		return err
	}
	return audit.Write(ctx, qtx, audit.Event{OrgID: &org, ActorKind: "system", Action: audit.MemberAdded, ResourceKind: "user", ResourceID: user.Handle,
		Detail: map[string]any{"rol": role, "via": "terminal"}})
}
