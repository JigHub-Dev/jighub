package idioma

import (
	"context"
	"errors"
)

// Los paquetes de dominio devuelven errores que la web enseña tal cual. Uno declarado así se lee en el idioma de quien mira;
// Error() sigue dando el español, que es lo que hoy leen la API, los registros y las pruebas.
type errorTexto struct{ t Texto }

// NuevoError es un error con su mensaje en los dos idiomas. Se compara con errors.Is como cualquier otro centinela.
func NuevoError(t Texto) error { return &errorTexto{t} }

func (e *errorTexto) Error() string { return e.t.En(ES) }

// Texto es el mensaje en los dos idiomas. Un tipo de error propio que lo tenga también se traduce.
func (e *errorTexto) Texto() Texto { return e.t }

// Mensaje es lo que hay que enseñar de err en el idioma de ctx: la traducción de su cadena y, si no hay ninguna,
// err.Error(). Un error con datos (una cifra, un nombre) la compone él con un método Mensaje(ctx), que manda sobre un
// centinela traducido al que envuelva.
func Mensaje(ctx context.Context, err error) string {
	var conDatos interface{ Mensaje(context.Context) string }
	if errors.As(err, &conDatos) {
		return conDatos.Mensaje(ctx)
	}
	var con interface{ Texto() Texto }
	if errors.As(err, &con) {
		return con.Texto().T(ctx)
	}
	return err.Error()
}
