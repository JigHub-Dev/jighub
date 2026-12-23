package authz

import "testing"

func TestColeccionesYPerfilSonDeLosQueSeMarcan(t *testing.T) {
	for _, a := range []Action{OrgCollections, UserProfile} {
		if !IsTokenMarked(a) || !IsTerminalOnly(a) || IsTokenGrantable(a) {
			t.Errorf("%s: se marca a propósito y ninguna aplicación lo pide sola", a)
		}
	}
}

func TestElEstadoDeSeguridadSeLeeConElPermisoMarcado(t *testing.T) {
	if !IsTokenMarked(OrgSecurityRead) || IsTokenGrantable(OrgSecurityRead) || IsTokenMarked(OrgSecurity) {
		t.Error("leer se marca; cambiar la política no lo lleva ningún token")
	}
}

func TestLaAuditoriaEsDeLasQueSeMarcan(t *testing.T) {
	if !IsTokenMarked(OrgAudit) || !IsTerminalOnly(OrgAudit) || IsTokenGrantable(OrgAudit) {
		t.Errorf("%s: se marca a propósito y ninguna aplicación lo pide sola", OrgAudit)
	}
}

func TestElInformeDeAccesosEsDeLosQueSeMarcan(t *testing.T) {
	for _, a := range []Action{OrgAccessReport, ProjectAccessReport} {
		if !IsTokenMarked(a) || !IsTerminalOnly(a) || IsTokenGrantable(a) {
			t.Errorf("%s: se marca a propósito y ninguna aplicación lo pide sola", a)
		}
	}
}
