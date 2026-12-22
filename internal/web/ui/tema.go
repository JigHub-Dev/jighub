package ui

import "context"

type temaKey struct{}

// ConTema deja en el contexto el tema que la persona eligió ("claro" u "oscuro"; vacío es «sistema»), para lo que se pinta
// en el servidor según el tema.
func ConTema(ctx context.Context, tema string) context.Context {
	return context.WithValue(ctx, temaKey{}, tema)
}

// mediaEsquema es el atributo media de lo que va una vez por esquema de color ("light" o "dark"): sigue al sistema salvo que
// la persona haya elegido tema.
func mediaEsquema(tema, esquema string) string {
	if tema != "claro" && tema != "oscuro" {
		return "(prefers-color-scheme: " + esquema + ")"
	}
	if (tema == "oscuro") == (esquema == "dark") {
		return "all"
	}
	return "not all"
}

// TemaDe devuelve el tema elegido, o vacío en «sistema».
func TemaDe(ctx context.Context) string {
	t, _ := ctx.Value(temaKey{}).(string)
	return t
}
