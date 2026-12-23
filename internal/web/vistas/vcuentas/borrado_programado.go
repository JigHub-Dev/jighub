package vcuentas

import (
	"jighub/internal/onboarding"
	"jighub/internal/web/vistas/vbase"
)

// DeletionVM es la página del borrado programado.
type DeletionVM struct {
	vbase.ProjectSettingsVM
	Pending     *onboarding.ScheduledDeletion
	CanSchedule bool
	CanCancel   bool
	JigID       string
	Days        int
}
