package proposals

// Un runner es la máquina de una persona y ejecuta lo de los proyectos que ella eligió. El código de alguien sin permiso para
// entrar cambios solo llega ahí si lo aprueba ella. La cola de jig reparte por proyecto, no por tronco ni por máquina, así que
// una aprobación no puede valer para unas máquinas y para otras no: con máquinas de dos personas, ninguna decide por la otra.

import (
	"context"
	"strings"

	"jighub/internal/rls"
	"jighub/internal/store"
)

// RunnerOwners son los nombres de quienes tienen una máquina asignada al proyecto, haya dado señales o no: en la cola de jig un
// trabajo espera a que se conecte.
func (s *Service) RunnerOwners(ctx context.Context, p store.Project) ([]string, error) {
	// De todas las organizaciones: una fila que la seguridad por filas escondiera dejaría pasar el código.
	return s.q.ListProjectRunnerOwners(rls.Maintenance(ctx, "¿de quién son las máquinas que prueban este proyecto?"), p.ID)
}

// RunnerVeto dice por qué `handle` no puede dejar que las máquinas del proyecto ejecuten código de alguien de fuera; vacío si
// puede (no hay ninguna, o todas son suyas).
func RunnerVeto(owners []string, handle string) string {
	mine := true
	for _, o := range owners {
		mine = mine && o == handle
	}
	switch {
	case mine:
		return ""
	case len(owners) == 1:
		return "Sin probar: las pruebas de este proyecto corren en la máquina de @" + owners[0] + ", y ahí el código de alguien de fuera solo corre si @" + owners[0] + " lo aprueba."
	}
	return "Sin probar: las pruebas de este proyecto corren en máquinas de @" + strings.Join(owners, " y @") + ". Ninguna de esas personas decide por las otras, así que el código de alguien de fuera no se prueba."
}
