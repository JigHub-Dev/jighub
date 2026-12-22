package auth

import "testing"

func TestSignupDomainOK(t *testing.T) {
	libre, solo := &Service{}, &Service{SignupDomains: []string{"empresa.com", "filial.es"}}
	if !libre.signupDomainOK("ana@cualquiera.org", false) || !libre.signupDomainOK("", false) {
		t.Error("sin lista entra cualquiera")
	}
	for _, c := range []struct {
		email        string
		proven, vale bool
	}{
		{"ana@empresa.com", true, true},
		{"ana@EMPRESA.com", true, true},
		{"ana@filial.es", true, true},
		{"ana@empresa.com", false, false},
		{"ana@otra.com", true, false},
		{"ana@sub.empresa.com", true, false},
		{"ana@empresa.com.malo.net", true, false},
		{"ana@empresa.com@malo.net", true, false},
		{"empresa.com", true, false},
		{"", true, false},
	} {
		if solo.signupDomainOK(c.email, c.proven) != c.vale {
			t.Errorf("%q demostrado=%v: %v", c.email, c.proven, !c.vale)
		}
	}
}
