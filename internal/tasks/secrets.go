package tasks

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/secretbox"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Topes del valor de un secreto.
const (
	MinSecretRunes = 8
	MaxSecretBytes = 32 << 10
)

// Errores que las capas de arriba enseñan. Ninguno lleva el valor de un secreto.
var (
	ErrAdminOnly        = idioma.NuevoError(textos.EntregaCSecretoSoloAdmin)
	ErrSecretName       = idioma.NuevoError(textos.EntregaCSecretoNombre)
	ErrSecretValue      = idioma.NuevoError(textos.EntregaCSecretoValor)
	ErrTooManySecrets   = textos.EntregaFCon(errors.New(textos.EntregaCSecretoDemasiados.T(textos.EntregaAES(), MaxSecrets)), func(ctx context.Context) string { return textos.EntregaCSecretoDemasiados.T(ctx, MaxSecrets) })
	ErrNoSuchSecret     = idioma.NuevoError(textos.EntregaCSecretoNoExiste)
	ErrNotAccepted      = idioma.NuevoError(textos.EntregaCSecretoSinAceptar)
	ErrRunnerNotAllowed = idioma.NuevoError(textos.EntregaCSecretoMaquina)
)

// MissingSecretError: la tarea nombra un secreto que el proyecto no tiene.
type MissingSecretError struct{ Name string }

func (e *MissingSecretError) Error() string { return e.Mensaje(textos.EntregaAES()) }

// Mensaje es Error en el idioma de ctx.
func (e *MissingSecretError) Mensaje(ctx context.Context) string {
	return textos.EntregaCSecretoFalta.T(ctx, e.Name)
}

var secretName = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

// reservedNames son variables que mandan en cómo corre la orden: jig las rechaza.
var reservedNames = []string{"PATH", "HOME", "SHELL", "TMPDIR", "RUSTUP_HOME", "BASH_ENV", "ENV", "IFS"}

// CheckSecretName dice si un nombre vale para un secreto: llega a la orden como variable de entorno.
func CheckSecretName(name string) error {
	if !secretName.MatchString(name) || slices.Contains(reservedNames, name) {
		return ErrSecretName
	}
	for _, p := range []string{"JIG_", "PARAM_", "LD_", "DYLD_"} {
		if strings.HasPrefix(name, p) {
			return ErrSecretName
		}
	}
	return nil
}

// cleanValue iguala los saltos de línea que manda un formulario y quita el que se cuela al pegar un valor de una línea.
func cleanValue(v string) (string, error) {
	v = strings.ReplaceAll(v, "\r\n", "\n")
	if strings.Count(v, "\n") == 1 {
		v = strings.TrimSuffix(v, "\n")
	}
	if len(v) > MaxSecretBytes || !utf8.ValidString(v) || utf8.RuneCountInString(v) < MinSecretRunes || strings.ContainsRune(v, 0) {
		return "", ErrSecretValue
	}
	return v, nil
}

// Secrets guarda los secretos de las tareas y decide quién los recibe.
type Secrets struct {
	pool   *pgxpool.Pool
	q      store.Querier
	az     *authz.Authorizer
	master []byte
}

// NewSecrets crea el servicio. master es la clave maestra de la instalación.
func NewSecrets(pool *pgxpool.Pool, q store.Querier, az *authz.Authorizer, master []byte) *Secrets {
	return &Secrets{pool: pool, q: q, az: az, master: master}
}

// aad ata el texto cifrado a su proyecto y su nombre: copiado a otra fila no se abre.
func aad(project uuid.UUID, name string) string {
	return "task-secret:" + project.String() + ":" + name
}

// inTx hace el cambio y su línea de auditoría juntos.
func (s *Secrets) inTx(ctx context.Context, fn func(q *store.Queries) error) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := fn(store.New(tx)); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func event(p store.Project, actor authz.Actor, action, kind, id, ip string, detail map[string]any) audit.Event {
	org := p.OrgID
	if detail == nil {
		detail = map[string]any{}
	}
	detail["project"] = p.Slug
	return audit.Event{OrgID: &org, Action: action, ResourceKind: kind, ResourceID: id, IP: ip, Detail: detail}.By(actor)
}

// SecretInfo es lo que se enseña de un secreto: nunca el valor.
type SecretInfo struct {
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
	UpdatedBy string // nombre de la cuenta; vacío si ya no existe
}

// List son los secretos del proyecto, para quien administra.
func (s *Secrets) List(ctx context.Context, actor authz.Actor, p store.Project) ([]SecretInfo, error) {
	if !s.CanAdmin(ctx, actor, p) {
		return nil, ErrAdminOnly
	}
	rows, err := s.q.ListTaskSecrets(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]SecretInfo, len(rows))
	for i, r := range rows {
		out[i] = SecretInfo{Name: r.Name, CreatedAt: r.CreatedAt.Time, UpdatedAt: r.UpdatedAt.Time, UpdatedBy: r.UpdatedByHandle}
	}
	return out, nil
}

// Set guarda un secreto nuevo o sustituye el valor de uno que existe.
func (s *Secrets) Set(ctx context.Context, actor authz.Actor, p store.Project, name, value, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	if err := CheckSecretName(name); err != nil {
		return err
	}
	value, err := cleanValue(value)
	if err != nil {
		return err
	}
	sealed, err := secretbox.Seal(s.master, aad(p.ID, name), []byte(value))
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		if _, err := q.LockTaskProject(ctx, p.ID); err != nil {
			return err
		}
		have, err := q.ListTaskSecrets(ctx, p.ID)
		if err != nil {
			return err
		}
		replaced := false
		for _, h := range have {
			replaced = replaced || h.Name == name
		}
		if !replaced && len(have) >= MaxSecrets {
			return ErrTooManySecrets
		}
		by := actor.ID
		if err := q.UpsertTaskSecret(ctx, store.UpsertTaskSecretParams{ProjectID: p.ID, Name: name, Sealed: sealed, UpdatedBy: &by}); err != nil {
			return err
		}
		return audit.Write(ctx, q, event(p, actor, audit.TaskSecretSet, "task_secret", name, ip, map[string]any{"replaced": replaced}))
	})
}

// Delete borra un secreto. Las tareas que lo nombran dejan de poder recibirlo.
func (s *Secrets) Delete(ctx context.Context, actor authz.Actor, p store.Project, name, ip string) error {
	if !s.CanAdmin(ctx, actor, p) {
		return ErrAdminOnly
	}
	return s.inTx(ctx, func(q *store.Queries) error {
		n, err := q.DeleteTaskSecret(ctx, store.DeleteTaskSecretParams{ProjectID: p.ID, Name: name})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoSuchSecret
		}
		return audit.Write(ctx, q, event(p, actor, audit.TaskSecretDeleted, "task_secret", name, ip, nil))
	})
}

// open descifra los secretos nombrados que existan.
func (s *Secrets) open(ctx context.Context, project uuid.UUID, names []string) (map[string]string, error) {
	out := map[string]string{}
	if len(names) == 0 {
		return out, nil
	}
	rows, err := s.q.ListTaskSecretValues(ctx, store.ListTaskSecretValuesParams{ProjectID: project, Names: names})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		plain, err := secretbox.Open(s.master, aad(project, r.Name), r.Sealed)
		if err != nil {
			why := textos.EntregaAFrase(func(ctx context.Context) string { return textos.EntregaCSecretoNoSeAbre.T(ctx, r.Name) })
			return nil, textos.EntregaFCon(errors.New(why.ES()), why)
		}
		out[r.Name] = string(plain)
	}
	return out, nil
}

// For son los secretos de una entrega a una máquina (contrato.go dice qué comprueba quién). Todos o ninguno.
func (s *Secrets) For(ctx context.Context, del Delivery) (map[string]string, error) {
	d, p := del.Task, del.Project
	if !d.HasSecrets() {
		return map[string]string{}, nil
	}
	if err := d.Runnable(); err != nil {
		return nil, err
	}
	accepted, err := s.Accepted(ctx, p.ID, d)
	if err != nil {
		return nil, err
	}
	if !accepted {
		return nil, ErrNotAccepted
	}
	allowed, err := s.q.TaskRunnerAllowed(ctx, store.TaskRunnerAllowedParams{ProjectID: p.ID, RunnerID: del.RunnerID})
	if err != nil {
		return nil, err
	}
	if !allowed {
		return nil, ErrRunnerNotAllowed
	}
	out, err := s.open(ctx, p.ID, d.Secrets)
	if err != nil {
		return nil, err
	}
	for _, name := range d.Secrets {
		if _, ok := out[name]; !ok {
			return nil, &MissingSecretError{Name: name}
		}
	}
	return out, nil
}

// deliveredEvent es la línea de auditoría de una entrega; la escribe quien entrega (keepDelivered).
func deliveredEvent(del Delivery) audit.Event {
	org := del.Project.OrgID
	return audit.Event{OrgID: &org, ActorKind: "system", Action: audit.TaskSecretsDelivered, ResourceKind: "task_run",
		ResourceID: del.RunID.String(), IP: del.IP, Detail: map[string]any{"project": del.Project.Slug, "task": del.Task.Name,
			"runner": del.RunnerID.String(), "secrets": del.Task.Secrets}}
}

// deliveredAAD ata lo entregado a su ejecución.
func deliveredAAD(run uuid.UUID) string { return "task-run:" + run.String() }

// Masker prepara el tapado de una ejecución: los secretos que nombra con su valor de ahora y lo que se le entregó, que puede
// haber cambiado o no existir ya.
func (s *Secrets) Masker(ctx context.Context, run store.TaskRun) (*Masker, error) {
	values, err := s.open(ctx, run.ProjectID, run.SecretNames)
	if err != nil {
		return nil, err
	}
	if len(run.Delivered) > 0 {
		plain, err := secretbox.Open(s.master, deliveredAAD(run.ID), run.Delivered)
		if err != nil {
			return nil, idioma.NuevoError(textos.EntregaCEntregadoNoSeAbre)
		}
		var sent map[string]string
		if err := json.Unmarshal(plain, &sent); err != nil {
			return nil, err
		}
		for name, v := range sent {
			values[name+" entregado"] = v // ningún nombre de secreto lleva espacios
		}
	}
	return NewMasker(values), nil
}
