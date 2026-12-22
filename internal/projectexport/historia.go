package projectexport

// El archivo no lleva la historia del código. La página, `LEEME.md` e `indice.json` lo dicen con el mismo texto y la misma orden.
//
// La orden es la del espejo git de jig (`jig help git`; `git_export` en su protocolo), y solo sirve en la máquina de jigd: por red,
// jigd escribiría en su propio disco (o la rechaza, si solo aloja) y `jig clone` baja la punta sin historia.

import "jighub/internal/store"

// CodeHistory es cómo llevarse la historia del código de un proyecto.
type CodeHistory struct {
	Included bool   `json:"incluida"`
	Where    string `json:"donde_se_ejecuta"`
	Command  string `json:"orden"`
	Result   string `json:"que_deja"`
	Private  string `json:"rutas_privadas"`
}

// History da la orden de p, con su nombre en jigd.
func History(p store.Project) CodeHistory {
	folder := p.Slug + "-git"
	return CodeHistory{
		Where: "En la máquina del servidor de jig de este jighub, con el mismo usuario y JIG_HOME que jigd. Desde tu equipo no se puede: " +
			"`jig clone` trae solo la punta, sin historia. Si no entras en ese servidor, pídeselo a quien lo administra.",
		Command: "jig git export --project " + p.JigdProject + " " + folder,
		Result: "Un repositorio git en " + folder + " (carpeta nueva o vacía donde jigd pueda escribir), rama main, con una confirmación " +
			"por cada @N del tronco principal. Hace falta git en esa máquina.",
		Private: "Si jig.toml tiene rutas [export] private, la orden se niega; con --include-private salen también, y esa copia no se publica.",
	}
}
