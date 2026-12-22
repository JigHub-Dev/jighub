package scim

import (
	"testing"

	"github.com/google/uuid"

	"jighub/internal/accounts"
)

func TestUserPatchFormasDeOktaYEntra(t *testing.T) {
	cases := []struct {
		name  string
		body  string
		check func(t *testing.T, in accounts.ScimUserInput)
	}{
		{"Okta desactiva con valor objeto sin path",
			`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","value":{"active":false}}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || *in.Active {
					t.Errorf("active = %v, se esperaba false", in.Active)
				}
			}},
		{"Entra manda op con mayúscula y booleano como texto",
			`{"Operations":[{"op":"Replace","path":"active","value":"False"}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || *in.Active {
					t.Errorf("active = %v, se esperaba false", in.Active)
				}
			}},
		{"Entra reactiva",
			`{"Operations":[{"op":"Replace","path":"active","value":"True"}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || !*in.Active {
					t.Errorf("active = %v, se esperaba true", in.Active)
				}
			}},
		{"active booleano real",
			`{"Operations":[{"op":"replace","path":"active","value":true}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || !*in.Active {
					t.Errorf("active = %v", in.Active)
				}
			}},
		{"atributos de nombre y correo en un solo objeto",
			`{"Operations":[{"op":"replace","value":{"displayName":"Ana Pérez","userName":"ANA@acme.com","externalId":"00u1","emails":[{"value":"ana@acme.com","type":"work","primary":true}]}}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.DisplayName == nil || *in.DisplayName != "Ana Pérez" || in.UserName == nil || *in.UserName != "ANA@acme.com" ||
					in.ExternalID == nil || *in.ExternalID != "00u1" || in.Email == nil || *in.Email != "ana@acme.com" {
					t.Errorf("entrada inesperada: %+v", in)
				}
			}},
		{"Entra cambia el correo con filtro en el path",
			`{"Operations":[{"op":"Replace","path":"emails[type eq \"work\"].value","value":"ana.p@acme.com"}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Email == nil || *in.Email != "ana.p@acme.com" {
					t.Errorf("correo = %v", in.Email)
				}
			}},
		{"nombre formateado por subatributo",
			`{"Operations":[{"op":"replace","path":"name.formatted","value":"Ana P."}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.DisplayName == nil || *in.DisplayName != "Ana P." {
					t.Errorf("nombre = %v", in.DisplayName)
				}
			}},
		{"givenName suelto se ignora",
			`{"Operations":[{"op":"replace","path":"name.givenName","value":"Ana"},{"op":"remove","path":"name.familyName"}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.DisplayName != nil {
					t.Errorf("no debería cambiar el nombre: %v", *in.DisplayName)
				}
			}},
		{"atributos desconocidos o de extensión se ignoran",
			`{"Operations":[{"op":"replace","path":"urn:ietf:params:scim:schemas:extension:enterprise:2.0:User:department","value":"X"},{"op":"add","path":"phoneNumbers","value":[{"value":"1"}]}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in != (accounts.ScimUserInput{}) {
					t.Errorf("no debería cambiar nada: %+v", in)
				}
			}},
		{"externalId se quita",
			`{"Operations":[{"op":"remove","path":"externalId"}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.ExternalID == nil || *in.ExternalID != "" {
					t.Errorf("externalId = %v, se esperaba vacío", in.ExternalID)
				}
			}},
		{"el rol se pide por roles",
			`{"Operations":[{"op":"replace","path":"roles","value":[{"value":"maintainer","primary":true}]}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Role == nil || *in.Role != "maintainer" {
					t.Errorf("rol = %v", in.Role)
				}
			}},
		{"path con el esquema completo",
			`{"Operations":[{"op":"replace","path":"urn:ietf:params:scim:schemas:core:2.0:User:active","value":false}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || *in.Active {
					t.Errorf("active = %v", in.Active)
				}
			}},
		{"varias operaciones: la última gana",
			`{"Operations":[{"op":"replace","path":"active","value":false},{"op":"replace","path":"active","value":true}]}`,
			func(t *testing.T, in accounts.ScimUserInput) {
				if in.Active == nil || !*in.Active {
					t.Errorf("active = %v", in.Active)
				}
			}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in, err := UserPatch([]byte(c.body))
			if err != nil {
				t.Fatal(err)
			}
			c.check(t, in)
		})
	}
}

func TestUserPatchErrores(t *testing.T) {
	bad := map[string]struct{ body, scimType string }{
		"JSON roto":                  {`{`, "invalidSyntax"},
		"sin operaciones":            {`{"Operations":[]}`, "invalidSyntax"},
		"operación desconocida":      {`{"Operations":[{"op":"move","path":"active","value":true}]}`, "invalidSyntax"},
		"remove sin path":            {`{"Operations":[{"op":"remove"}]}`, "invalidSyntax"},
		"sin path y valor no objeto": {`{"Operations":[{"op":"replace","value":"x"}]}`, "invalidSyntax"},
		"active no booleano":         {`{"Operations":[{"op":"replace","path":"active","value":"quizá"}]}`, "invalidValue"},
		"active se quita":            {`{"Operations":[{"op":"remove","path":"active"}]}`, "invalidValue"},
		"userName se quita":          {`{"Operations":[{"op":"remove","path":"userName"}]}`, "invalidValue"},
		"demasiadas operaciones":     {tooMany(), "invalidSyntax"},
	}
	for name, c := range bad {
		_, err := UserPatch([]byte(c.body))
		pe, ok := err.(*patchError)
		if !ok {
			t.Errorf("%s: error %v, se esperaba un error de PATCH", name, err)
			continue
		}
		if pe.scimType != c.scimType {
			t.Errorf("%s: scimType %q, se esperaba %q", name, pe.scimType, c.scimType)
		}
	}
}

func tooMany() string {
	ops := ""
	for i := 0; i < 101; i++ {
		if i > 0 {
			ops += ","
		}
		ops += `{"op":"replace","path":"active","value":true}`
	}
	return `{"Operations":[` + ops + `]}`
}

func TestGroupPatchMiembros(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	body := func(ops string) []byte { return []byte(`{"Operations":[` + ops + `]}`) }

	in, err := GroupPatch(body(`{"op":"Add","path":"members","value":[{"value":"` + a.String() + `"},{"value":"` + b.String() + `","display":"Beto"}]}`))
	if err != nil || len(in.Add) != 2 || in.Add[0] != a || in.Add[1] != b || len(in.Remove) != 0 || in.SetMembers != nil {
		t.Fatalf("add: %+v %v", in, err)
	}

	in, err = GroupPatch(body(`{"op":"Remove","path":"members[value eq \"` + a.String() + `\"]"}`))
	if err != nil || len(in.Remove) != 1 || in.Remove[0] != a || len(in.Add) != 0 {
		t.Fatalf("remove con filtro: %+v %v", in, err)
	}

	in, err = GroupPatch(body(`{"op":"remove","path":"members","value":[{"value":"` + b.String() + `"}]}`))
	if err != nil || len(in.Remove) != 1 || in.Remove[0] != b {
		t.Fatalf("remove con valor: %+v %v", in, err)
	}

	in, err = GroupPatch(body(`{"op":"remove","path":"members"}`))
	if err != nil || in.SetMembers == nil || len(*in.SetMembers) != 0 {
		t.Fatalf("remove members sin más vacía el grupo: %+v %v", in, err)
	}

	in, err = GroupPatch(body(`{"op":"replace","path":"members","value":[{"value":"` + c.String() + `"}]}`))
	if err != nil || in.SetMembers == nil || len(*in.SetMembers) != 1 || (*in.SetMembers)[0] != c {
		t.Fatalf("replace: %+v %v", in, err)
	}

	// Añadir y luego quitar el mismo id deja solo el quitar; quitar y luego añadir, solo el añadir.
	in, err = GroupPatch(body(`{"op":"add","path":"members","value":[{"value":"` + a.String() + `"}]},{"op":"remove","path":"members[value eq \"` + a.String() + `\"]"}`))
	if err != nil || len(in.Add) != 0 || len(in.Remove) != 1 {
		t.Fatalf("add y remove del mismo id: %+v %v", in, err)
	}
	in, err = GroupPatch(body(`{"op":"remove","path":"members[value eq \"` + a.String() + `\"]"},{"op":"add","path":"members","value":[{"value":"` + a.String() + `"}]}`))
	if err != nil || len(in.Remove) != 0 || len(in.Add) != 1 {
		t.Fatalf("remove y add del mismo id: %+v %v", in, err)
	}

	in, err = GroupPatch(body(`{"op":"replace","value":{"displayName":"Plataforma","externalId":"g-1"}}`))
	if err != nil || in.DisplayName == nil || *in.DisplayName != "Plataforma" || in.ExternalID == nil || *in.ExternalID != "g-1" {
		t.Fatalf("objeto sin path: %+v %v", in, err)
	}
	in, err = GroupPatch(body(`{"op":"replace","path":"displayName","value":"Otro"}`))
	if err != nil || in.DisplayName == nil || *in.DisplayName != "Otro" {
		t.Fatalf("displayName: %+v %v", in, err)
	}

	// Un id que no es uuid se rechaza solo a él; un filtro raro es un error, y las bajas de al lado se entienden igual.
	in, err = GroupPatch(body(`{"op":"add","path":"members","value":[{"value":"no-es-uuid"},{"value":"` + a.String() + `"}]}`))
	if err != nil || len(in.Add) != 1 || len(in.Rejected) != 1 || in.Rejected[0] != "no-es-uuid" {
		t.Errorf("un id que no es uuid va aparte: %+v %v", in, err)
	}
	for _, mala := range []string{`{"op":"borrar","path":"members"}`, `{"op":"remove","path":"members[display eq \"x\"]"}`, `{"op":"add","path":"members","value":7}`} {
		in, err = GroupPatch(body(mala + `,{"op":"remove","path":"members[value eq \"` + b.String() + `\"]"}`))
		if err == nil || len(in.Remove) != 1 || in.Remove[0] != b {
			t.Errorf("%s: el error y la baja: %+v %v", mala, in, err)
		}
	}
	if _, err = GroupPatch(body(`{"op":"remove","path":"members[display eq \"x\"]"}`)); err == nil {
		t.Error("un filtro que no es value eq debería fallar")
	}
}

func TestUserInputDePost(t *testing.T) {
	in, err := UserInput([]byte(`{
		"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],
		"userName":"Ana@Acme.com","externalId":"00u1",
		"name":{"givenName":"Ana","familyName":"Pérez"},
		"emails":[{"value":"otro@acme.com","type":"home"},{"value":"ana@acme.com","type":"work","primary":false}],
		"active":true,"roles":[{"value":"reader"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if *in.UserName != "Ana@Acme.com" || *in.ExternalID != "00u1" || *in.DisplayName != "Ana Pérez" || *in.Email != "ana@acme.com" || !*in.Active || *in.Role != "reader" {
		t.Errorf("entrada inesperada: %+v", in)
	}
	// Sin active, sin roles, sin nombre: nada se inventa.
	in, err = UserInput([]byte(`{"userName":"x@y.com"}`))
	if err != nil || in.Active != nil || in.Role != nil || in.DisplayName != nil || in.Email != nil || in.ExternalID != nil {
		t.Errorf("entrada mínima: %+v %v", in, err)
	}
	// active como texto (Entra) y un valor que no es booleano.
	in, err = UserInput([]byte(`{"userName":"x@y.com","active":"False"}`))
	if err != nil || in.Active == nil || *in.Active {
		t.Errorf("active como texto: %+v %v", in, err)
	}
	if _, err = UserInput([]byte(`{"userName":"x@y.com","active":"tal vez"}`)); err == nil {
		t.Error("active inválido debería fallar")
	}
	if _, err = UserInput([]byte(`no es json`)); err == nil {
		t.Error("un cuerpo que no es JSON debería fallar")
	}
}

func TestGroupInput(t *testing.T) {
	a := uuid.New()
	in, err := GroupInput([]byte(`{"displayName":"Plataforma","externalId":"g1","members":[{"value":"` + a.String() + `"}]}`))
	if err != nil || *in.DisplayName != "Plataforma" || in.SetMembers == nil || len(*in.SetMembers) != 1 {
		t.Fatalf("%+v %v", in, err)
	}
	in, err = GroupInput([]byte(`{"displayName":"Vacío","members":[]}`))
	if err != nil || in.SetMembers == nil || len(*in.SetMembers) != 0 {
		t.Fatalf("un grupo sin miembros declarados los vacía: %+v %v", in, err)
	}
	in, err = GroupInput([]byte(`{"displayName":"Sin lista"}`))
	if err != nil || in.SetMembers != nil {
		t.Fatalf("sin members no cambia a nadie: %+v %v", in, err)
	}
}
