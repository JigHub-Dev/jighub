package tokens

// Lo que se firma hacia jigd se apunta antes de entregarlo, para cortar solo a quien llevaba un proyecto que se cierre. Canje
// y cierre no se cruzan: quien firma toma una foto de la base antes de calcular el alcance y apunta con los proyectos
// bloqueados contra un cierre, mirando que ninguno se haya cerrado desde la foto.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/scope"
)

// Registro es donde queda apuntado lo firmado (lo cumple *cortejigd.Cortes).
type Registro interface {
	// Foto dice qué había confirmado la base en este momento.
	Foto(ctx context.Context) (string, error)
	// Anotar apunta un token con sus proyectos bloqueados contra un cierre. Si alguno se cerró después de la foto no apunta
	// nada y devuelve cuáles; `*` dice que se retiró algo y el token lleva `all:`.
	Anotar(ctx context.Context, foto, sub, jti, alcances string, vence time.Time) (cerrados []string, err error)
}

type antesKey struct{}

type antes struct {
	foto string
	hora time.Time
}

// Antes se llama antes de calcular el alcance de un token hacia jigd: sin eso no se firma.
func (e *Exchanger) Antes(ctx context.Context) (context.Context, error) {
	if e.Emitidos == nil {
		return ctx, nil
	}
	hora := e.now()
	foto, err := e.Emitidos.Foto(ctx)
	if err != nil {
		return ctx, fmt.Errorf("foto antes de calcular el alcance: %w", err) // idioma: no: lo leen la API o los registros
	}
	return context.WithValue(ctx, antesKey{}, antes{foto: foto, hora: hora}), nil
}

// mint firma c y lo apunta antes de devolverlo: lo que no quedara apuntado no se podría cortar. Lo que se cerró mientras se
// calculaba sale del alcance y se firma otra vez. Por aquí pasa todo lo que se entrega a un cliente de jigd (canje, CI,
// `jig login` y runners).
func (e *Exchanger) mint(ctx context.Context, c Claims, backer uuid.UUID, now time.Time) (string, Claims, error) {
	if err := e.addCaps(ctx, &c); err != nil {
		slog.ErrorContext(ctx, "no se pudieron leer los topes: el token no se entrega", "cuenta", c.Sub, "error", err)
		return "", c, err
	}
	tok, out, err := e.mintNoted(ctx, c, backer, now)
	if err == nil && e.OnMint != nil {
		if err := e.OnMint(ctx, out); err != nil {
			slog.ErrorContext(ctx, "no se pudo apuntar lo firmado: no se entrega", "cuenta", out.Sub, "error", err)
			return "", c, fmt.Errorf("apuntar lo firmado: %w", err) // idioma: no: lo leen la API o los registros
		}
	}
	return tok, out, err
}

// addCaps pone en el token de un agente sus topes. Van antes de firmar: cuentan para lo que ocupa el token.
func (e *Exchanger) addCaps(ctx context.Context, c *Claims) error {
	if e.Caps == nil || c.Kind != "agent" {
		return nil
	}
	agent, err := uuid.Parse(c.UID)
	if err != nil {
		return nil // no es de una cuenta: no tiene topes
	}
	c.MaxChangesPerHour, c.MaxFilesPerChange, err = e.Caps(ctx, agent)
	if err != nil {
		return fmt.Errorf("topes del agente: %w", err) // idioma: no: lo leen la API o los registros
	}
	return nil
}

func (e *Exchanger) mintNoted(ctx context.Context, c Claims, backer uuid.UUID, now time.Time) (string, Claims, error) {
	if e.Emitidos == nil {
		return e.mintFitting(ctx, c, backer, now)
	}
	a, ok := ctx.Value(antesKey{}).(antes)
	if !ok {
		return "", c, errors.New("no se tomó la foto antes de calcular el alcance: no se firma") // idioma: no: lo leen la API o los registros
	}
	for {
		tok, out, err := e.mintFitting(ctx, c, backer, now)
		if err != nil {
			return tok, out, err
		}
		cerrados, err := e.Emitidos.Anotar(ctx, a.foto, out.Sub, out.Jti, out.Scope, time.Unix(out.Exp, 0))
		if err != nil {
			slog.ErrorContext(ctx, "no se pudo apuntar lo que alcanza el token: no se entrega", "cuenta", out.Sub, "error", err)
			return "", c, fmt.Errorf("apuntar lo firmado: %w", err) // idioma: no: lo leen la API o los registros
		}
		if len(cerrados) == 0 {
			return tok, out, nil
		}
		menos := sinCerrados(c.Scope, cerrados)
		if menos == c.Scope { // cada vuelta quita algo, o no se entrega
			return "", c, errors.New("el acceso cambió mientras se firmaba") // idioma: no: lo leen la API o los registros
		}
		c.Scope = menos
	}
}

// sinCerrados quita de una lista de alcances los de esos proyectos; `*` quita los `all:`.
func sinCerrados(alcances string, cerrados []string) string {
	var out []string
	for _, a := range strings.Fields(alcances) {
		if nombre, ok := scopeProject(a); ok && slices.Contains(cerrados, nombre) {
			continue
		}
		if strings.HasPrefix(a, scope.All("")) && slices.Contains(cerrados, "*") {
			continue
		}
		out = append(out, a)
	}
	return strings.Join(out, " ")
}
