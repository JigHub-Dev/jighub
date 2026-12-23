package migrate

import "testing"

// Solo cuenta lo que de verdad vive en el origen: ni un repositorio con nombre parecido, ni el origen nombrado en la ruta
// de otro servidor, ni las líneas de procedencia.
func TestStillAtOriginMatching(t *testing.T) {
	gh := marksOf("github", "github.com/Acme/App")
	for link, want := range map[string]bool{
		"https://github.com/acme/app":                           true,
		"https://GitHub.com/Acme/App/issues/3":                  true,
		"https://www.github.com/acme/app#readme":                true,
		"https://github.com/user-attachments/assets/1":          true,
		"https://raw.githubusercontent.com/acme/app/main/a.png": true,
		"https://github.com/acme/app-otra":                      false,
		"https://github.com.fuera.test/acme/app":                false,
		"https://fuera.test/github.com/acme/app":                false,
		"https://fuera.test/?u=https%3A%2F%2Fgithub.com%2Facme": false,
		"https://github.com/acme":                               false,
		"javascript:alert(1)//github.com/acme/app":              false,
	} {
		if gh.match(link) != want {
			t.Errorf("github %s: %v", link, !want)
		}
	}
	gt := marksOf("gitea", "git.empresa.test/gitea/acme/app")
	if !gt.match("https://git.empresa.test/gitea/attachments/x") || gt.match("https://git.empresa.test/gitea/otro/repo") {
		t.Error("gitea")
	}
	if got := marksOf("gitlab", "gitlab.com/g/a_b").patterns()[0]; got != `%gitlab.com/g/a\_b%` {
		t.Errorf("patrón: %s", got)
	}

	list := pendingList{marks: gh, reasons: map[string]string{"https://github.com/acme/app/files/1/a.zip": "No se copió: pesa demasiado"},
		seen: map[[2]string]bool{}}
	body := "*Importado de GitHub · [ver el original](https://github.com/acme/app/issues/1)*\n\nMira https://github.com/acme/app/pull/2 " +
		"y [a.zip](https://github.com/acme/app/files/1/a.zip), otra vez https://github.com/acme/app/pull/2\n\n`https://github.com/acme/app/no`\n\n" +
		"*Importado de [acme/app#1](https://github.com/acme/app/issues/1) el 2024-01-01.*"
	list.add("Issue #1", "/e/p/issues/1", body)
	got := list.report()
	if got.Total != 2 || !got.Links[0].File || got.Links[0].Reason != "No se copió: pesa demasiado" || got.Links[1].File ||
		got.Links[1].URL != "https://github.com/acme/app/pull/2" {
		t.Fatalf("informe: %+v", got)
	}
}
