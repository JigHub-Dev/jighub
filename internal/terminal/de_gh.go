package terminal

// Quien viene de `gh` escribe sus órdenes de memoria: a las más usadas que aquí se llaman de otra forma se contesta con la de
// jh. No son alias, no corre nada: solo lo dice. Se busca por las dos primeras palabras y, si no, por la primera.
var deGH = map[string]string{
	"pr":                   "propuesta",
	"pr checkout":          "propuesta descargar",
	"pr checks":            "propuesta falta",
	"pr close":             "propuesta cerrar",
	"pr comment":           "propuesta comentar",
	"pr create":            "propuesta abrir",
	"pr diff":              "propuesta diff",
	"pr edit":              "propuesta editar",
	"pr ready":             "propuesta listo",
	"pr reopen":            "propuesta reabrir",
	"pr revert":            "propuesta deshacer",
	"pr update-branch":     "propuesta al-dia",
	"pr list":              "propuestas",
	"pr merge":             "propuesta unir",
	"pr review":            "propuesta revisar",
	"pr status":            "estado",
	"pr view":              "propuesta ver",
	"issue close":          "issue cerrar",
	"issue comment":        "issue comentar",
	"issue create":         "issue abrir",
	"issue edit":           "issue editar",
	"issue pin":            "issue fijar",
	"issue reopen":         "issue reabrir",
	"issue status":         "buscar-issues",
	"issue transfer":       "issue lote",
	"issue unpin":          "issue desfijar",
	"issue list":           "issues",
	"issue view":           "issue ver",
	"repo":                 "proyecto",
	"repo archive":         "proyecto archivar",
	"repo autolink":        "referencias",
	"repo edit":            "proyecto editar",
	"repo rename":          "proyecto renombrar",
	"repo sync":            "proyecto traer",
	"repo unarchive":       "proyecto reabrir",
	"repo clone":           "proyecto descargar",
	"repo create":          "proyecto crear",
	"repo fork":            "proyecto derivar",
	"repo list":            "proyectos",
	"repo view":            "proyecto ver",
	"run":                  "tarea",
	"run cancel":           "tarea cancelar",
	"run download":         "tarea bajar",
	"run list":             "tarea ejecuciones",
	"run rerun":            "tarea repetir",
	"run view":             "tarea ver",
	"run watch":            "esperar tarea",
	"release":              "version",
	"release create":       "version crear",
	"release delete":       "version borrar",
	"release edit":         "version editar",
	"release upload":       "version subir",
	"release download":     "version bajar",
	"release delete-asset": "version quitar-archivo",
	"release list":         "versiones",
	"release view":         "version ver",
	"auth login":           "entrar",
	"auth logout":          "salir",
	"auth status":          "quien",
	"browse":               "abrir",
	"label":                "etiquetas",
	"label clone":          "ajustes copiar",
	"label create":         "etiqueta crear",
	"label delete":         "etiqueta borrar",
	"label edit":           "etiqueta editar",
	"search":               "buscar",
	"search commits":       "buscar-cambios",
	"search issues":        "buscar-issues",
	"search prs":           "buscar-issues",
	"search repos":         "explorar",
	"alias delete":         "alias quitar",
	"alias list":           "alias lista",
	"alias set":            "alias poner",
	"completion":           "completar",
	"org list":             "organizaciones",
	"ruleset":              "proyecto reglas",
	"ruleset check":        "puedo-entrar",
	"workflow":             "tareas",
	"workflow run":         "tarea ejecutar",
	"status":               "estado",
}

// ordenDeGH es la de jh para lo escrito como en gh; «» si no es de las conocidas.
func ordenDeGH(palabras []string) string {
	if len(palabras) >= 2 {
		if o, ok := deGH[palabras[0]+" "+palabras[1]]; ok {
			return o
		}
	}
	if len(palabras) > 0 {
		return deGH[palabras[0]]
	}
	return ""
}
