package licencia

// Resumen dice en pocas palabras qué deja hacer una licencia conocida, qué pide y qué no da (como choosealicense.com). Es
// orientativo: manda el texto.
type Resumen struct{ Permite, Pide, NoDa []string }

var (
	libre    = []string{"Uso comercial", "Modificar", "Distribuir", "Uso privado"}
	patentes = []string{"Uso comercial", "Modificar", "Distribuir", "Uso privado", "Uso de patentes"}
	sinMas   = []string{"Garantía", "Responsabilidad del autor"}
)

const (
	conAviso   = "Incluir la licencia y el aviso de copyright"
	conFuente  = "Publicar el código fuente"
	conMisma   = "Usar la misma licencia"
	conCambios = "Indicar los cambios"
)

var resumenes = map[string]Resumen{
	"MIT":          {libre, []string{conAviso}, sinMas},
	"ISC":          {libre, []string{conAviso}, sinMas},
	"BSD-2-Clause": {libre, []string{conAviso}, sinMas},
	"BSD-3-Clause": {libre, []string{conAviso}, sinMas},
	"0BSD":         {libre, nil, sinMas},
	"Unlicense":    {libre, nil, sinMas},
	"CC0-1.0":      {libre, nil, []string{"Garantía", "Responsabilidad del autor", "Derechos de patente", "Derechos de marca"}},
	"BSL-1.0":      {libre, []string{"Incluir la licencia y el aviso al distribuir el código fuente"}, sinMas},
	"Apache-2.0":   {patentes, []string{conAviso, conCambios}, []string{"Garantía", "Responsabilidad del autor", "Derechos de marca"}},
	"MPL-2.0":      {patentes, []string{conAviso, conFuente, "Usar la misma licencia en esos archivos"}, []string{"Garantía", "Responsabilidad del autor", "Derechos de marca"}},
	"GPL-2.0":      {libre, []string{conAviso, conCambios, conFuente, conMisma}, sinMas},
	"GPL-3.0":      {patentes, []string{conAviso, conCambios, conFuente, conMisma}, sinMas},
	"LGPL-3.0":     {patentes, []string{conAviso, conCambios, conFuente, "Usar la misma licencia en la biblioteca"}, sinMas},
	"AGPL-3.0":     {patentes, []string{conAviso, conCambios, conFuente, conMisma, "Ofrecer el código a quien lo usa por la red"}, sinMas},
}

// Resume es el resumen de la licencia spdx, si es una de las conocidas.
func Resume(spdx string) (Resumen, bool) {
	r, ok := resumenes[spdx]
	return r, ok
}
