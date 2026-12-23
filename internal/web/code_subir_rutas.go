package web

import (
	"jighub/internal/escritura"
	"jighub/internal/udiff"
)

// Qué rutas admite la subida desde el navegador, qué se deja fuera, qué parece un secreto y qué rutas de un mismo envío chocan
// entre sí. Las reglas viven en internal/escritura (las comparte la API); web/src/islands/subir.js repite las listas para decirlo
// antes de subir.

// UploadProblem es por qué una ruta no se puede subir.
type UploadProblem = escritura.Problem

// Topes de las rutas, además de los de checkEditPath: con ellos, lo que se guarda por cada subida queda acotado.
const (
	uploadDepthMax = escritura.DepthMax // carpetas anidadas
	uploadPathsMax = escritura.PathsMax // bytes de todas las rutas de una subida juntas
)

var (
	uploadSkipped    = escritura.Skipped
	uploadSkipWhy    = escritura.SkipWhy
	checkUploadPath  = escritura.CheckUploadPath
	secretName       = escritura.SecretName
	secretContent    = escritura.SecretContent
	secretLine       = escritura.SecretLine
	blockedName      = udiff.BlockedName
	blockedWhy       = udiff.BlockedWhy
	uploadPathLimit  = escritura.PathLimit
	uploadPathsLimit = escritura.PathsLimit
	uploadClashes    = escritura.Clashes
)
