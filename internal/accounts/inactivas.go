package accounts

// Desactivar las cuentas inactivas, en bloque o solas (docs: ayuda «cuentas-inactivas»). Desactivar es lo mismo que desde
// Administración: se corta lo que la cuenta tenía para actuar, no se borra nada y se puede reactivar. Quién queda fuera lo
// decide cuentas.Inactivas.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/cuentas"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// SettingInactiveDays es la clave de instance_settings con los días tras los que se desactiva sola una cuenta; sin ella, o 0,
// no se desactiva nada solo.
const SettingInactiveDays = "inactive_disable_days"

// DefaultInactiveDays son los días que se miran al listar si no hay política.
const DefaultInactiveDays = 90

// MinInactiveDays es lo menos que se admite: con menos, unas vacaciones desactivan a media empresa.
const MinInactiveDays = 30

// CheckInactiveDays dice por qué esos días no valen.
func CheckInactiveDays(days int) error {
	if days < MinInactiveDays || days > cuentas.MaxDias {
		return errVisto(KindInvalid, func(ctx context.Context) string {
			return textos.OrgDInactiveRange.T(ctx, MinInactiveDays, cuentas.MaxDias)
		})
	}
	return nil
}

// ReadInactiveDays lee la política; 0: apagada. Lo que no se entienda cuenta como apagada.
func ReadInactiveDays(ctx context.Context, q store.Querier) (int, error) {
	v, err := q.GetInstanceSetting(ctx, SettingInactiveDays)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(v)
	if err != nil || CheckInactiveDays(n) != nil {
		return 0, nil
	}
	return n, nil
}

// WriteInactiveDays guarda la política (0: apagada) y la anota. No decide quién puede: lo llaman SetInactiveDays y
// «jighub admin inactivas» (by nil).
func WriteInactiveDays(ctx context.Context, q store.Querier, days int, by *uuid.UUID, ev audit.Event) error {
	if days != 0 {
		if err := CheckInactiveDays(days); err != nil {
			return err
		}
	}
	if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: SettingInactiveDays, Value: strconv.Itoa(days), UpdatedBy: by}); err != nil {
		return err
	}
	ev.Action, ev.ResourceKind, ev.ResourceID = audit.InactivePolicySet, "instance", "cuentas-inactivas"
	ev.Detail = map[string]any{"dias": days}
	return audit.Write(ctx, q, ev)
}

// mustAdminByAnyDoor es mustAdmin para lo que también llega por la API, MCP y jh: el permiso de administrar la instalación no
// es de token, así que se pregunta por la persona, y solo si su token no está recortado.
func (s *Service) mustAdminByAnyDoor(ctx context.Context, c Caller) error {
	if t := c.Actor.Token; t != nil && c.Actor.IsHuman() && len(t.ProjectIDs) == 0 && len(t.OrgIDs) == 0 && t.PerProject == nil && t.Only == nil {
		c.Actor.Token = nil
	}
	return s.mustAdmin(ctx, c, "cuentas")
}

// InactiveAccounts es la lista de quién lleva days o más sin actividad (0: los de la política o, apagada, 90) y la política.
func (s *Service) InactiveAccounts(ctx context.Context, c Caller, days int) (list []cuentas.Inactiva, used, auto int, err error) {
	if err = s.mustAdminByAnyDoor(ctx, c); err != nil {
		return nil, 0, 0, err
	}
	if auto, err = ReadInactiveDays(ctx, s.q); err != nil {
		return nil, 0, 0, err
	}
	if used = days; used == 0 {
		if used = auto; used == 0 {
			used = DefaultInactiveDays
		}
	}
	if err = CheckInactiveDays(used); err != nil {
		return nil, 0, 0, err
	}
	list, err = cuentas.Inactivas(ctx, s.pool, s.now(), used)
	return list, used, auto, err
}

// SetInactiveDays enciende (days ≥ MinInactiveDays) o apaga (0) la desactivación automática.
func (s *Service) SetInactiveDays(ctx context.Context, c Caller, days int) error {
	if err := s.mustAdminByAnyDoor(ctx, c); err != nil {
		return err
	}
	by := c.Actor.ID
	return s.tx(ctx, nil, func(q *store.Queries) error {
		return WriteInactiveDays(ctx, q, days, &by, audit.Event{IP: c.IP}.By(c.Actor))
	})
}

// InactiveRun es lo que hizo una pasada. Failed lleva «usuario: motivo».
type InactiveRun struct {
	Disabled []string
	Kept     []cuentas.Inactiva // inactivas que se dejan: administran o dirigen solas una organización
	Failed   []string
}

// DisableInactive desactiva las cuentas con days o más sin actividad. Con only, solo esas (y solo si siguen inactivas).
func (s *Service) DisableInactive(ctx context.Context, c Caller, days int, only []string) (InactiveRun, error) {
	if err := s.mustAdminByAnyDoor(ctx, c); err != nil {
		return InactiveRun{}, err
	}
	if err := CheckInactiveDays(days); err != nil {
		return InactiveRun{}, err
	}
	return s.disableInactive(ctx, c, days, only, 0)
}

// RetireInactiveAccounts es la pasada automática: si la política está encendida, desactiva hasta limit cuentas. Devuelve cuántas.
func (s *Service) RetireInactiveAccounts(ctx context.Context, limit int) (int, error) {
	days, err := ReadInactiveDays(ctx, s.q)
	if err != nil || days == 0 {
		return 0, err
	}
	run, err := s.disableInactive(ctx, Caller{}, days, nil, limit)
	for _, f := range run.Failed {
		slog.WarnContext(ctx, "cuentas inactivas: no se pudo desactivar", "detalle", f)
	}
	return len(run.Disabled), err
}

// disableInactive desactiva una a una: un fallo en una no detiene las demás. limit 0: sin tope. Un Caller vacío es el sistema.
func (s *Service) disableInactive(ctx context.Context, c Caller, days int, only []string, limit int) (InactiveRun, error) {
	run := InactiveRun{Disabled: []string{}, Kept: []cuentas.Inactiva{}, Failed: []string{}}
	list, err := cuentas.Inactivas(ctx, s.pool, s.now(), days)
	if err != nil {
		return run, err
	}
	for _, x := range list {
		if len(only) > 0 && !slices.Contains(only, x.Usuario) || x.ID == c.Actor.ID {
			continue
		}
		if x.Motivo != "" {
			run.Kept = append(run.Kept, x)
			continue
		}
		if limit > 0 && len(run.Disabled) >= limit {
			break
		}
		if _, err := s.setDisabled(ctx, c, x.Usuario, true); err != nil {
			run.Failed = append(run.Failed, x.Usuario+": "+err.Error())
			continue
		}
		run.Disabled = append(run.Disabled, x.Usuario)
	}
	if len(run.Disabled) == 0 {
		return run, nil
	}
	ev := audit.Event{Action: audit.InactiveDisabled, ResourceKind: "instance", ResourceID: "cuentas-inactivas", IP: c.IP,
		Detail: map[string]any{"dias": days, "cuentas": run.Disabled}}
	if c.Actor.ID == uuid.Nil {
		ev.ActorKind = "system"
	} else {
		ev = ev.By(c.Actor)
	}
	return run, s.tx(ctx, nil, func(q *store.Queries) error { return audit.Write(ctx, q, ev) })
}
