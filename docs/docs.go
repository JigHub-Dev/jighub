// Package docs incrusta las guías de docs/ que jighub también muestra en su ayuda: el archivo de aquí es la única fuente.
package docs

import _ "embed"

// GuiaGitHub es docs/GUIA-DE-GITHUB-A-JIGHUB.md; la ayuda la sirve en /ayuda/de-github-a-jighub.
//
//go:embed GUIA-DE-GITHUB-A-JIGHUB.md
var GuiaGitHub string

// GuiaAgenteJH es docs/GUIA-AGENTE-JH.md; la ayuda la sirve en /ayuda/llevar-un-proyecto-con-jh.
//
//go:embed GUIA-AGENTE-JH.md
var GuiaAgenteJH string
