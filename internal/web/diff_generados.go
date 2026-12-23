package web

import "jighub/internal/resumenrev"

// Los archivos que escribe una herramienta (candados de dependencias, código generado, minificados) llegan plegados en el diff
// cuando cambian mucho (docs/diseno/TIPOS-DE-ARCHIVO.md). Cuáles son lo dice el resumen de revisión (internal/resumenrev).
func isGenerated(rel string) bool { return resumenrev.Generated(rel) }
