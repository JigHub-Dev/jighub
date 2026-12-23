package authz

import "testing"

// instance.manage solo se gana marcándolo: ni una aplicación ni un alcance de los de antes lo lleva.
func TestElPermisoDeInstalacionSeMarca(t *testing.T) {
	if !IsTokenMarked(InstanceManage) || !IsTerminalOnly(InstanceManage) || IsTokenGrantable(InstanceManage) || ActionLabel(InstanceManage) == "" {
		t.Errorf("%s no está solo entre los marcados, o no tiene nombre", InstanceManage)
	}
}
