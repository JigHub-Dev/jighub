// Package retencion dice cuánto se guardan la auditoría y el historial de webhooks de la instalación y borra la auditoría
// vencida. Lo cambia quien administra el servidor (jighub admin retencion); sin tocar nada rigen los plazos de siempre. Acortar
// un plazo no borra hasta pasados unos días, para poder deshacerlo (docs/RETENCION.md). El de las ejecuciones es de cada
// proyecto (task_retention).
package retencion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/store"
)

// Lo que tiene plazo.
const (
	Auditoria = "auditoria"
	Webhooks  = "webhooks"
)

// Plazo es lo que tarda en regir un plazo más corto que el que había.
const Plazo = 7 * 24 * time.Hour

// Clase es un registro con plazo. Defecto 0: se guarda para siempre, y 0 se puede volver a poner.
type Clase struct {
	Nombre, Unidad, Que string
	Defecto, Min, Max   int
}

// Clases en el orden en que se listan.
var Clases = []Clase{
	{Nombre: Auditoria, Unidad: "meses", Que: "registro de auditoría (se borra por meses enteros)", Defecto: 0, Min: 6, Max: 600}, // idioma: no: terminal
	{Nombre: Webhooks, Unidad: "días", Que: "historial de entregas de webhooks", Defecto: 30, Min: 1, Max: 365},                   // idioma: no: terminal
}

// ClaseDe busca por nombre.
func ClaseDe(name string) (Clase, bool) {
	for _, c := range Clases {
		if c.Nombre == name {
			return c, true
		}
	}
	return Clase{}, false
}

// Ajuste es lo guardado: Valor rige desde Desde y hasta entonces rige Antes.
type Ajuste struct {
	Valor int       `json:"valor"`
	Antes int       `json:"antes"`
	Desde time.Time `json:"desde"`
}

// Vigente es el plazo que rige en ese momento.
func (a Ajuste) Vigente(now time.Time) int {
	if now.Before(a.Desde) {
		return a.Antes
	}
	return a.Valor
}

// Lector y Escritor son lo que hace falta de la base (los cumple *store.Queries).
type Lector interface {
	GetInstanceSetting(ctx context.Context, key string) (string, error)
}

type Escritor interface {
	Lector
	SetInstanceSetting(ctx context.Context, arg store.SetInstanceSettingParams) error
}

func clave(name string) string { return "retencion." + name }

// Leer da lo guardado de esa clase o, si nunca se cambió, su defecto. Si lo guardado no se entiende, es un error: quien
// barre no borra con un plazo adivinado.
func Leer(ctx context.Context, q Lector, name string) (Ajuste, error) {
	c, ok := ClaseDe(name)
	if !ok {
		return Ajuste{}, fmt.Errorf("retención: no hay nada llamado %q", name) // idioma: no: terminal
	}
	def := Ajuste{Valor: c.Defecto, Antes: c.Defecto}
	v, err := q.GetInstanceSetting(ctx, clave(name))
	if errors.Is(err, pgx.ErrNoRows) {
		return def, nil
	} else if err != nil {
		return Ajuste{}, err
	}
	var a Ajuste
	if err := json.Unmarshal([]byte(v), &a); err != nil || !c.vale(a.Valor) || !c.vale(a.Antes) {
		return Ajuste{}, fmt.Errorf("retención: lo guardado de %s no se entiende (vuelve a ponerlo con jighub admin retencion)", name) // idioma: no: terminal
	}
	return a, nil
}

func (c Clase) vale(n int) bool { return (n == 0 && c.Defecto == 0) || (n >= c.Min && n <= c.Max) }

// Valor es el plazo vigente.
func Valor(ctx context.Context, q Lector, name string, now time.Time) (int, error) {
	a, err := Leer(ctx, q, name)
	return a.Vigente(now), err
}

// Poner cambia el plazo. Alargarlo rige ya; acortarlo, pasado Plazo.
func Poner(ctx context.Context, q Escritor, name string, value int, now time.Time) (Ajuste, error) {
	c, ok := ClaseDe(name)
	if !ok {
		return Ajuste{}, fmt.Errorf("retención: no hay nada llamado %q", name) // idioma: no: terminal
	}
	if !c.vale(value) {
		extra := ""
		if c.Defecto == 0 {
			extra = ", o 0 para guardarlo siempre" // idioma: no: terminal
		}
		return Ajuste{}, fmt.Errorf("retención: %s va de %d a %d %s%s", name, c.Min, c.Max, c.Unidad, extra) // idioma: no: terminal
	}
	old, err := Leer(ctx, q, name)
	if err != nil {
		old = Ajuste{Valor: c.Defecto, Antes: c.Defecto} // lo guardado no vale: se sustituye
	}
	current := old.Vigente(now)
	a := Ajuste{Valor: value, Antes: value, Desde: now.UTC().Truncate(time.Second)}
	if shorter := value != 0 && (current == 0 || value < current); shorter {
		a.Antes, a.Desde = current, a.Desde.Add(Plazo)
	}
	b, err := json.Marshal(a)
	if err != nil {
		return Ajuste{}, err
	}
	return a, q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: clave(name), Value: string(b)})
}
