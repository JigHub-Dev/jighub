// Package politica son los topes de toda la instalación, por encima de las reglas de cada organización y sin que ninguna pueda
// saltárselos:
//
//   - visibilidad máxima: ningún proyecto, tablero ni fragmento es más visible que el tope (la base lo aplica, migración
//     20261233100000, y la aplicación lo dice antes con un error claro);
//   - modo privado: sin sesión ni token no se ve nada (la puerta de internal/web y authz para quien es anónimo; en jig no queda
//     ningún proyecto público, store.ListJigdProjectVisibility);
//   - caducidad máxima de tokens: rige como el tope de días de una organización, sobre todas (store.ListTokenDayRules).
//
// Se guardan en instance_settings, sin fila cuando no hay tope. Por la API, jh y MCP solo se endurecen; aflojarlos es cosa del
// servidor («jighub admin topes»), como conceder un permiso.
package politica

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

// Claves de instance_settings. La base (la migración) y las consultas de reglas.sql y visibilidad.sql las nombran así.
const (
	SettingMaxVisibility = "tope_visibilidad"      // «internal» o «private»
	SettingPrivateMode   = "modo_privado"          // «true»
	SettingTokenDays     = "tope_dias_token"       // 1..MaxTokenDays
	SettingTokenSince    = "tope_dias_token_desde" // RFC 3339 con fracción: lo emitido antes no se corta de golpe
	SettingPublicReads   = "lecturas_publicas"     // «true»: clonar sin cuenta los proyectos públicos; sin fila, apagado
	// SettingReadsApplied lo escribe «lecturas aplicar» en el servidor: «true» cuando jigd y su proxy ya dejan leer sin cuenta.
	// Sin fila (nunca se aplicó, o un despliegue que no las abre) no se ofrece.
	SettingReadsApplied = "lecturas_aplicadas"
)

// Las visibilidades, de menos a más.
const (
	Private  = "private"
	Internal = "internal"
	Public   = "public"
)

// MaxTokenDays es el tope de días más largo que se puede poner (el mismo que el de las reglas de una organización).
const MaxTokenDays = 90

// Limits son los topes que rigen. El valor cero de una instalación sin topes es Limits{MaxVisibility: Public}.
type Limits struct {
	MaxVisibility string `json:"max_visibility"`
	PrivateMode   bool   `json:"private_mode"`
	MaxTokenDays  int    `json:"max_token_days"` // 0: sin tope
}

// Reader lee un ajuste de la instalación (store.Querier).
type Reader interface {
	GetInstanceSetting(ctx context.Context, key string) (string, error)
}

func setting(ctx context.Context, r Reader, key string) (string, error) {
	v, err := r.GetInstanceSetting(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return v, err
}

// PrivateMode dice si sin sesión no se ve nada.
func PrivateMode(ctx context.Context, r Reader) (bool, error) {
	v, err := setting(ctx, r, SettingPrivateMode)
	return v == "true", err
}

// MaxVisibility es la visibilidad máxima de la instalación; Public sin tope.
func MaxVisibility(ctx context.Context, r Reader) (string, error) {
	v, err := setting(ctx, r, SettingMaxVisibility)
	if err != nil {
		return "", err
	}
	if v != Private && v != Internal {
		return Public, nil
	}
	return v, nil
}

// PublicReads dice si jig deja leer sin cuenta los proyectos públicos: el interruptor de la instalación, sin modo privado ni
// tope de visibilidad.
func PublicReads(ctx context.Context, r Reader) (bool, error) {
	v, err := setting(ctx, r, SettingPublicReads)
	if err != nil || v != "true" {
		return false, err
	}
	private, err := PrivateMode(ctx, r)
	if err != nil || private {
		return false, err
	}
	most, err := MaxVisibility(ctx, r)
	return err == nil && most == Public, err
}

// ReadsApplied dice si leer sin cuenta funciona de verdad: encendido en jighub y aplicado en el servidor.
func ReadsApplied(ctx context.Context, r Reader) (bool, error) {
	on, err := PublicReads(ctx, r)
	if err != nil || !on {
		return false, err
	}
	v, err := setting(ctx, r, SettingReadsApplied)
	return v == "true", err
}

// Read lee los tres topes.
func Read(ctx context.Context, r Reader) (l Limits, err error) {
	if l.MaxVisibility, err = MaxVisibility(ctx, r); err != nil {
		return l, err
	}
	if l.PrivateMode, err = PrivateMode(ctx, r); err != nil {
		return l, err
	}
	days, err := setting(ctx, r, SettingTokenDays)
	if err != nil {
		return l, err
	}
	if n, err := strconv.Atoi(days); err == nil && n > 0 {
		l.MaxTokenDays = n
	}
	return l, nil
}

// Rank ordena las visibilidades: lo desconocido cuenta como privado, igual que jighub_rango en la base.
func Rank(visibility string) int {
	switch visibility {
	case Public:
		return 2
	case Internal:
		return 1
	}
	return 0
}

// Allows dice si el tope de la instalación admite esa visibilidad.
func (l Limits) Allows(visibility string) bool {
	return l.MaxVisibility == "" || Rank(visibility) <= Rank(l.MaxVisibility)
}

// TokenLife es la vida más larga de un token; 0 sin tope.
func (l Limits) TokenLife() time.Duration { return time.Duration(l.MaxTokenDays) * 24 * time.Hour }
