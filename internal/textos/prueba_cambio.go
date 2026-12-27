package textos

import "jighub/internal/idioma"

// La prueba de un cambio, arriba en su página (vrevision/prueba.templ).
var (
	PruebaCambioTitulo     = t("Proof of this change", "La prueba de este cambio")
	PruebaCambioComprobado = t("How it was checked", "Cómo se comprobó")
	PruebaCambioAdjuntos   = t("Attached", "Adjuntos")
	PruebaCambioNuevas     = idioma.NuevoPlural("It adds %s test.", "It adds %s tests.", "Añade %s prueba.", "Añade %s pruebas.")
)
