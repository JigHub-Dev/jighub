package web

import "jighub/internal/textos"

// Avisos de la pantalla de sub-issues y dependencias (issues.go y relations.go de internal/issues). Van aparte para no
// chocar con la tabla de avisos de issues.go, que tocan muchos a la vez.
func init() {
	avisoDeIssues("issue-cerrado-con-hijos", "aviso", textos.IssuesNAvisoIssueCerradoConHijos)
	avisoDeIssues("rel-ok", "ok", textos.IssuesNAvisoRelOk)
	avisoDeIssues("rel-quitada", "ok", textos.IssuesNAvisoRelQuitada)
	avisoDeIssues("rel-hijo-creado", "ok", textos.IssuesNAvisoRelHijoCreado)
	avisoDeIssues("rel-ordenado", "ok", textos.IssuesNAvisoRelOrdenado)
	avisoDeIssues("rel-orden", "aviso", textos.IssuesNAvisoRelOrden)
	avisoDeIssues("rel-mismo", "aviso", textos.IssuesNAvisoRelMismo)
	avisoDeIssues("rel-numero", "aviso", textos.IssuesNAvisoRelNumero)
	avisoDeIssues("rel-inexistente", "aviso", textos.IssuesNAvisoRelInexistente)
	avisoDeIssues("rel-ciclo-padre", "aviso", textos.IssuesNAvisoRelCicloPadre)
	avisoDeIssues("rel-profundo", "aviso", textos.IssuesNAvisoRelProfundo)
	avisoDeIssues("rel-ciclo-dep", "aviso", textos.IssuesNAvisoRelCicloDep)
}
