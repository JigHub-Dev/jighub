package web

// Avisos de la pantalla de sub-issues y dependencias (issues.go y relations.go de internal/issues). Van aparte para no
// chocar con la tabla de avisos de issues.go, que tocan muchos a la vez.
func init() {
	for k, v := range map[string][2]string{
		"issue-cerrado-con-hijos": {"aviso", "Issue cerrado. Todavía tiene sub-issues abiertos: siguen abiertos y puedes cerrarlos aparte."},
		"rel-ok":                  {"ok", "Relación guardada."},
		"rel-hijo-creado":         {"ok", "Sub-issue abierto."},
		"rel-ordenado":            {"ok", "Orden guardado."},
		"rel-orden":               {"aviso", "Ese issue no es un sub-issue de este."},
		"rel-mismo":               {"aviso", "Un issue no puede relacionarse consigo mismo."},
		"rel-numero":              {"aviso", "Escribe el número del issue, por ejemplo #7."},
		"rel-inexistente":         {"aviso", "Ese número no es un issue de este proyecto."},
		"rel-ciclo-padre":         {"aviso", "Eso crearía un ciclo: ese issue ya cuelga de este."},
		"rel-profundo":            {"aviso", "Los sub-issues llegan hasta 8 niveles."},
		"rel-ciclo-dep":           {"aviso", "Eso crearía un ciclo de dependencias: ese issue ya depende de este."},
	} {
		flashTexts[k] = v
	}
}
