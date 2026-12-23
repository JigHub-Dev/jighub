package authz

import "testing"

// project.trunks solo se gana marcándolo: ni una aplicación ni un alcance de los de antes lo lleva.
func TestElPermisoDeTroncosSeMarca(t *testing.T) {
	if !IsTokenMarked(ProjectTrunks) || !IsTerminalOnly(ProjectTrunks) || IsTokenGrantable(ProjectTrunks) {
		t.Errorf("%s no está solo entre los marcados", ProjectTrunks)
	}
	if ActionLabel(ProjectTrunks) == "" || projectMin[ProjectTrunks] != projectMin[ProjectLand] {
		t.Errorf("sin nombre o con otra regla que entrar cambios: %q %+v", ActionLabel(ProjectTrunks), projectMin[ProjectTrunks])
	}
}
