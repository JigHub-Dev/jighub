package onboarding

import (
	"strings"
	"testing"
)

func TestRemoteSteps(t *testing.T) {
	commands := func(project string) string {
		var out []string
		for _, st := range RemoteSteps("https://jighub.dev/", "https://jigd.ejemplo.com", "/luz/web", project) {
			out = append(out, st.Command)
		}
		return strings.Join(out, "\n")
	}
	once := "curl -fsSL https://jighub.dev/install.sh | sh\n" +
		"export PATH=\"$HOME/.jig/bin:$PATH\"\n" +
		"jig login https://jigd.ejemplo.com"
	if got := commands(""); got != once {
		t.Errorf("sin proyecto:\n%s", got)
	}
	want := once + "\n" +
		"jig clone https://jigd.ejemplo.com/luz.web\n" +
		"cd \"$(jig --server https://jigd.ejemplo.com --project luz.web start \"describe la tarea\" | head -1)\"\n" +
		"jig sync\n" +
		"jig land \"por qué lo haces\"\n" +
		"jig release"
	if got := commands("luz.web"); got != want {
		t.Errorf("con proyecto:\n%s", got)
	}
}

// También con jigd en el mismo origen que jighub, como jighub.dev, va el nombre: así un proyecto recién creado se clona.
func TestCloneTarget(t *testing.T) {
	for server, want := range map[string]string{
		"https://jighub.dev":      "jig clone https://jighub.dev/luz.web",
		"https://JigHub.dev:443":  "jig clone https://JigHub.dev:443/luz.web",
		"https://jighub.dev:844":  "jig clone https://jighub.dev:844/luz.web",
		"https://jigd.jighub.dev": "jig clone https://jigd.jighub.dev/luz.web",
	} {
		if got := RemoteSteps("https://jighub.dev/", server, "/luz/web", "luz.web")[3].Command; got != want {
			t.Errorf("%s: %s", server, got)
		}
	}
}

// Quien llega invitado no tiene por qué saber qué hacer en Windows, sin rol, ni cómo se toma una tarea.
func TestRemoteStepsSeExplicanSolos(t *testing.T) {
	var notes strings.Builder
	for _, st := range RemoteSteps("https://jighub.dev", "https://jigd.ejemplo.com", "/luz/web", "luz.web") {
		notes.WriteString(st.Note + "\n")
	}
	for _, want := range []string{"WSL2", "Entrar cambios al tronco", "pulsa Aceptar", "Me encargo", "cierra #12", "Para mirar", "Contribuidor"} {
		if !strings.Contains(notes.String(), want) {
			t.Errorf("las notas no dicen %q", want)
		}
	}
}
