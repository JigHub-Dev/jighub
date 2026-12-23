package vcuentas

import (
	"jighub/internal/web/vistas/vbase"
)

// canMarkMembers: hay algo que hacer con los marcados.
func canMarkMembers(vm vbase.OrgVM) bool { return vm.CanManage || vm.CanTeams && len(vm.BulkTeams) > 0 }
