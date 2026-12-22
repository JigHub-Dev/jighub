package onboarding

// Lo que hace git contra una dirección ajena tiene un interruptor por función: JIGHUB_GIT_IMPORT=off apaga importar desde una
// dirección (también la pieza de código de una migración) y JIGHUB_GIT_MIRROR=off los espejos entrantes. Crear proyectos, subir
// carpetas y usar jig siguen igual. No tocan el aislamiento de git. En la nube están apagados si no se encienden; en una
// instalación de empresa, encendidos.

import "sync/atomic"

// GitImportSoon es lo que se dice a quien pide algo apagado.
const GitImportSoon = "Importar desde una dirección de git se abrirá pronto."

// GitMirrorSoon es lo mismo para los espejos.
const GitMirrorSoon = "Los espejos con git se abrirán pronto."

// gitImportClosed es el mismo dato para las páginas, que no ofrecen lo que está apagado. Lo pone New, como gitsandbox.Configure.
var gitImportClosed atomic.Bool

// GitImportOpen dice si se ofrece importar desde una dirección de git.
func GitImportOpen() bool { return !gitImportClosed.Load() }

func (s *Service) gitImport() error {
	if s.GitImportOff {
		return forbidden(GitImportSoon)
	}
	return nil
}

func (s *Service) gitMirror() error {
	if s.GitMirrorOff {
		return forbidden(GitMirrorSoon)
	}
	return nil
}
