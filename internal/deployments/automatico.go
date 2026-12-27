package deployments

// Entornos que piden solos: jighub apunta el pedido cuando hay algo nuevo que poner (un @N verificado, una versión publicada o
// lo que acaba bien en el entorno anterior). No ejecuta nada: el guion de quien despliega se entera por el webhook o mirando.
// El entorno conserva sus condiciones (visto bueno, esperas, ventana). Cada @N se pide una vez: cancelado o rechazado, no vuelve.

import (
	"context"
	"errors"
	"fmt"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// De dónde sale lo que un entorno pide solo.
const (
	AutoNone     = ""
	AutoVerified = "verde"    // cada @N verificado nuevo
	AutoRelease  = "version"  // cada versión publicada nueva (sin las preliminares)
	AutoPrevious = "anterior" // lo que acaba bien en el entorno anterior
)

var autoNotes = map[string]string{
	AutoVerified: "Pedido solo: @%d ya está verificado.",                // idioma: no (nota guardada y registro)
	AutoRelease:  "Pedido solo: @%d es una versión publicada.",          // idioma: no (nota guardada y registro)
	AutoPrevious: "Pedido solo: @%d acabó bien en el entorno anterior.", // idioma: no (nota guardada y registro)
}

// AutoRequests pide lo que toque en los entornos que piden solos.
func (s *Service) AutoRequests(ctx context.Context) error {
	all := rls.Maintenance(ctx, "pedir solos los despliegues de los entornos que lo tienen puesto, de cualquier organización") // idioma: no (nota guardada y registro)
	rows, err := s.q.ListAutoEnvironments(all)
	if err != nil {
		return err
	}
	var failed []error
	for _, r := range rows {
		if err := s.autoRequest(all, r); err != nil {
			failed = append(failed, fmt.Errorf("entorno %s: %w", r.ID, err))
		}
	}
	return errors.Join(failed...)
}

func (s *Service) autoRequest(ctx context.Context, r store.Environment) error {
	p, err := s.q.GetProjectByID(ctx, r.ProjectID)
	if err != nil {
		return err
	}
	if p.ArchivedAt.Valid {
		return nil
	}
	ctx = rls.WithOrg(ctx, p.OrgID)
	env, err := s.Environment(ctx, p, r.Name)
	if err != nil {
		return err
	}
	tx, err := s.autoTx(ctx, p, env)
	if err != nil || tx == 0 {
		return err
	}
	last, err := s.q.LastRequestedTx(ctx, store.LastRequestedTxParams{ProjectID: p.ID, EnvironmentID: env.ID})
	if err != nil || tx <= uint64(last) {
		return err
	}
	_, err = s.request(ctx, p, env, system, Request{Environment: env.Name, Tx: tx, Note: fmt.Sprintf(autoNotes[env.AutoRequest], tx)})
	var e *Error
	if errors.As(err, &e) { // una condición del entorno no se cumple todavía: se volverá a mirar
		return nil
	}
	return err
}

// autoTx es el @N que ese entorno pediría ahora; 0 si ninguno.
func (s *Service) autoTx(ctx context.Context, p store.Project, env Environment) (uint64, error) {
	switch env.AutoRequest {
	case AutoVerified:
		if s.Verified == nil {
			return 0, nil
		}
		green, err := s.Verified(ctx, p)
		if err != nil || green == 0 {
			return 0, err
		}
		// Aunque el entorno no lo exija: solo no se pide algo que todavía lleva lo que el verificador quitó.
		if change, _, err := s.Broken(ctx, p, green); err != nil || change != 0 {
			return 0, err
		}
		return green, nil
	case AutoRelease:
		tx, err := s.q.LatestReleaseTx(ctx, p.ID)
		return uint64(tx), err
	case AutoPrevious:
		envs, err := s.q.ListEnvironments(ctx, p.ID)
		if err != nil {
			return 0, err
		}
		prev, ok := previousOf(envs, env)
		if !ok {
			return 0, nil
		}
		current, err := s.current(ctx, p)
		if err != nil {
			return 0, err
		}
		return uint64(current[prev.ID].Tx), nil // sin nada puesto, 0
	}
	return 0, nil
}
