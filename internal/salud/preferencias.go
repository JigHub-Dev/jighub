package salud

// Qué comprobaciones avisan, por dónde y a quién. Cada comprobación cambiada tiene su fila «alerta_pref:<clave>» en
// instance_settings; sin fila rige lo de fábrica: correo a quien administra y webhook.

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

const (
	prefPrefix = "alerta_pref:"
	// MaxSilencio es lo más que se puede callar una comprobación; para siempre se apagan sus canales.
	MaxSilencio      = 90 * 24 * time.Hour
	maxDestinatarios = 10
)

// ErrComprobacion: no hay una comprobación con esa clave.
var ErrComprobacion = errors.New("salud: no hay una comprobación con esa clave") // idioma: no, la API contesta con su texto

// ErrPreferencia es un cambio de avisos mal pedido; el texto se le enseña a quien lo pide.
type ErrPreferencia struct{ dice func(context.Context) string }

func (e ErrPreferencia) Error() string {
	return e.dice(idioma.Con(context.Background(), string(idioma.ES)))
}

// Mensaje es Error en el idioma de ctx.
func (e ErrPreferencia) Mensaje(ctx context.Context) string { return e.dice(ctx) }

// Comprobacion es una de las cosas que se vigilan.
type Comprobacion struct{ Clave, Nombre string }

var nombres = []struct {
	clave  string
	nombre idioma.Texto
}{
	{Base, textos.OrgFCheckDB},
	{Jigd, textos.OrgFCheckJigd},
	{Cola, textos.OrgFCheckQueue},
	{Trabajos, textos.OrgFCheckJobs},
	{Vulnerabilidades, textos.OrgFCheckVulns},
	{Indice, textos.OrgFCheckIndex},
	{RespaldoAtrasado, textos.OrgFCheckBackup},
	{RespaldoFallido, textos.OrgFCheckBackupLast},
	{RespaldoSitio, textos.OrgFCheckBackupSpace},
	{Danado, textos.OrgFCheckDamaged},
	{Disco, textos.OrgFCheckDisk},
	{Memoria, textos.OrgFCheckMemory},
	{Certificado, textos.OrgFCheckCert},
	{CertificadoJigd, textos.OrgFCheckCertJigd},
	{CertificadoSitios, textos.OrgFCheckCertSites},
	{Correo, textos.OrgFCheckMail},
}

var comprobaciones = func() (out []Comprobacion) {
	for _, n := range nombres {
		out = append(out, Comprobacion{n.clave, n.nombre.En(idioma.ES)})
	}
	return out
}()

// NombreIn es el nombre de una comprobación en el idioma de ctx; la clave tal cual si no la hay.
func NombreIn(ctx context.Context, clave string) string {
	for _, n := range nombres {
		if n.clave == clave {
			return n.nombre.T(ctx)
		}
	}
	return clave
}

// Claves son las claves de todas las comprobaciones, separadas por comas, para los mensajes.
func Claves() string {
	out := make([]string, len(comprobaciones))
	for i, c := range comprobaciones {
		out[i] = c.Clave
	}
	return strings.Join(out, ", ")
}

func comprobacionDe(clave string) (Comprobacion, bool) {
	i := slices.IndexFunc(comprobaciones, func(c Comprobacion) bool { return c.Clave == clave })
	if i < 0 {
		return Comprobacion{}, false
	}
	return comprobaciones[i], true
}

// Preferencia es lo guardado de una comprobación. El valor cero es lo de fábrica.
type Preferencia struct {
	SinCorreo  bool        `json:"no_mail,omitempty"`
	SinWebhook bool        `json:"no_webhook,omitempty"`
	Para       []uuid.UUID `json:"to,omitempty"` // vacío: todos los que administran
	Hasta      time.Time   `json:"muted_until,omitzero"`
}

// Silenciada dice si ahora no avisa por ningún canal.
func (p Preferencia) Silenciada(now time.Time) bool { return p.Hasta.After(now) }

func (p Preferencia) deFabrica(now time.Time) bool {
	return !p.SinCorreo && !p.SinWebhook && len(p.Para) == 0 && !p.Silenciada(now)
}

// Cambio es lo que se quiere cambiar; lo que venga en nil se queda como estaba.
type Cambio struct {
	Correo, Webhook *bool
	Para            *[]string // nombres de usuario; vacío: todos los que administran
	Horas           *int      // silencio desde ahora; 0 lo quita
}

// AjustesDB es donde se guardan (*pgxpool.Pool).
type AjustesDB interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// Aviso es cómo avisa hoy una comprobación.
type Aviso struct {
	Clave, Nombre   string
	Correo, Webhook bool
	Para            []string   // nombres de usuario; vacío: todos los que administran
	Hasta           *time.Time // silenciada hasta entonces
}

// LeerPreferencias da lo guardado, por clave. Una fila que no se entiende se ignora: rige lo de fábrica.
func LeerPreferencias(ctx context.Context, db AjustesDB) (map[string]Preferencia, error) {
	rows, err := db.Query(ctx, `SELECT key, value FROM instance_settings WHERE starts_with(key, $1)`, prefPrefix)
	if err != nil {
		return nil, err
	}
	out := map[string]Preferencia{}
	var key, value string
	if _, err := pgx.ForEachRow(rows, []any{&key, &value}, func() error {
		var p Preferencia
		if json.Unmarshal([]byte(value), &p) == nil {
			out[strings.TrimPrefix(key, prefPrefix)] = p
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

type administrador struct {
	id              uuid.UUID
	usuario, correo string
}

// administradores son las personas activas que administran la instalación.
func administradores(ctx context.Context, db AjustesDB) ([]administrador, error) {
	rows, err := db.Query(ctx, `SELECT u.id, u.handle::text, COALESCE(NULLIF(u.email, ''), p.email, '')::text FROM users u
		LEFT JOIN notification_prefs p ON p.user_id = u.id
		WHERE u.is_instance_admin AND u.disabled_at IS NULL ORDER BY u.handle`)
	if err != nil {
		return nil, err
	}
	var out []administrador
	var a administrador
	if _, err := pgx.ForEachRow(rows, []any{&a.id, &a.usuario, &a.correo}, func() error {
		out = append(out, a)
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// correosDe son las direcciones de los elegidos que siguen administrando.
func correosDe(ctx context.Context, db AjustesDB, ids []uuid.UUID) ([]string, error) {
	admins, err := administradores(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, a := range admins {
		if a.correo != "" && slices.Contains(ids, a.id) {
			out = append(out, a.correo)
		}
	}
	return out, nil
}

func avisoDe(c Comprobacion, p Preferencia, admins []administrador, now time.Time) Aviso {
	a := Aviso{Clave: c.Clave, Nombre: c.Nombre, Correo: !p.SinCorreo, Webhook: !p.SinWebhook, Para: []string{}}
	for _, x := range admins {
		if slices.Contains(p.Para, x.id) {
			a.Para = append(a.Para, x.usuario)
		}
	}
	if p.Silenciada(now) {
		until := p.Hasta.UTC()
		a.Hasta = &until
	}
	return a
}

// Avisos es cómo avisa cada comprobación.
func Avisos(ctx context.Context, db AjustesDB, now time.Time) ([]Aviso, error) {
	prefs, err := LeerPreferencias(ctx, db)
	if err != nil {
		return nil, err
	}
	admins, err := administradores(ctx, db)
	if err != nil {
		return nil, err
	}
	out := make([]Aviso, len(comprobaciones))
	for i, c := range comprobaciones {
		out[i] = avisoDe(c, prefs[c.Clave], admins, now)
	}
	return out, nil
}

// CambiarAviso guarda el cambio de una comprobación y da cómo queda. by es quien lo hace; nil desde el servidor.
func CambiarAviso(ctx context.Context, db AjustesDB, clave string, c Cambio, by *uuid.UUID, now time.Time) (Aviso, error) {
	which, ok := comprobacionDe(clave)
	if !ok {
		return Aviso{}, ErrComprobacion
	}
	prefs, err := LeerPreferencias(ctx, db)
	if err != nil {
		return Aviso{}, err
	}
	admins, err := administradores(ctx, db)
	if err != nil {
		return Aviso{}, err
	}
	p := prefs[clave]
	if c.Correo != nil {
		p.SinCorreo = !*c.Correo
	}
	if c.Webhook != nil {
		p.SinWebhook = !*c.Webhook
	}
	if c.Para != nil {
		if len(*c.Para) > maxDestinatarios {
			return Aviso{}, ErrPreferencia{textos.OrgFAlertMaxPeople.T}
		}
		p.Para = nil
		for _, name := range *c.Para {
			name = strings.TrimPrefix(strings.TrimSpace(name), "@")
			i := slices.IndexFunc(admins, func(a administrador) bool { return strings.EqualFold(a.usuario, name) })
			if i < 0 {
				return Aviso{}, ErrPreferencia{func(ctx context.Context) string { return textos.OrgFAlertNotAdmin.T(ctx, name) }}
			}
			if !slices.Contains(p.Para, admins[i].id) {
				p.Para = append(p.Para, admins[i].id)
			}
		}
	}
	if c.Horas != nil {
		h := *c.Horas
		if h < 0 || h > int(MaxSilencio/time.Hour) {
			return Aviso{}, ErrPreferencia{textos.OrgFAlertMute.T}
		}
		p.Hasta = time.Time{}
		if h > 0 {
			p.Hasta = now.Add(time.Duration(h) * time.Hour).UTC().Truncate(time.Second)
			// Se olvida el aviso ya mandado: si al acabar el silencio sigue mal, vuelve a decirlo entonces.
			if _, err := db.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, "alerta:"+clave); err != nil {
				return Aviso{}, err
			}
		}
	}
	if p.deFabrica(now) {
		if err := QuitarAviso(ctx, db, clave); err != nil {
			return Aviso{}, err
		}
		return avisoDe(which, Preferencia{}, admins, now), nil
	}
	value, err := json.Marshal(p)
	if err != nil {
		return Aviso{}, err
	}
	if _, err := db.Exec(ctx, `INSERT INTO instance_settings (key, value, updated_by) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = now()`,
		prefPrefix+clave, string(value), by); err != nil {
		return Aviso{}, err
	}
	return avisoDe(which, p, admins, now), nil
}

// QuitarAviso devuelve una comprobación a lo de fábrica.
func QuitarAviso(ctx context.Context, db AjustesDB, clave string) error {
	if _, ok := comprobacionDe(clave); !ok {
		return ErrComprobacion
	}
	_, err := db.Exec(ctx, `DELETE FROM instance_settings WHERE key = $1`, prefPrefix+clave)
	return err
}

// Avisos, CambiarAviso y QuitarAviso sobre la base de la vigilancia, para la API.
func (v *Vigia) Avisos(ctx context.Context) ([]Aviso, error) { return Avisos(ctx, v.Pool, v.now()) }

func (v *Vigia) CambiarAviso(ctx context.Context, clave string, c Cambio, by *uuid.UUID) (Aviso, error) {
	return CambiarAviso(ctx, v.Pool, clave, c, by, v.now())
}

func (v *Vigia) QuitarAviso(ctx context.Context, clave string) error {
	return QuitarAviso(ctx, v.Pool, clave)
}

// PoliticaDisco es lo elegido para el aviso del disco cuando su correo lo manda otro (internal/espacio): a quién (vacío: a
// quien administra), si sale por correo y si está silenciado.
func (v *Vigia) PoliticaDisco(ctx context.Context) (para []uuid.UUID, correo, silenciado bool, err error) {
	prefs, err := LeerPreferencias(ctx, v.Pool)
	if err != nil {
		return nil, false, false, err
	}
	p := prefs[Disco]
	if len(p.Para) > 0 {
		admins, err := administradores(ctx, v.Pool)
		if err != nil {
			return nil, false, false, err
		}
		for _, a := range admins {
			if slices.Contains(p.Para, a.id) {
				para = append(para, a.id)
			}
		}
	}
	return para, !p.SinCorreo, p.Silenciada(v.now()), nil
}
