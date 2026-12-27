package onboarding

import (
	"context"
	"strings"

	"jighub/internal/terminalid"
	"jighub/internal/textos"
)

// Step es un paso de «Primeros pasos»: un comando que se copia tal cual.
type Step struct {
	Title   string
	Command string // vacío si el paso solo se explica
	Note    string
	// Said traduce el paso para la web; nil lo deja como está. Title, Command y Note van en español, que es lo que leen la
	// API, jh y la ayuda.
	Said *StepSaid
}

// StepSaid es un paso en el idioma de quien mira. Note y Command son nil cuando no cambian.
type StepSaid struct{ Title, Note, Command textos.EntregaAFrase }

// SaidStep arma un paso con su título y su explicación en los dos idiomas; note puede ser nil.
func SaidStep(command string, title, note textos.EntregaAFrase) Step {
	st := Step{Title: title.ES(), Command: command, Said: &StepSaid{Title: title, Note: note}}
	if note != nil {
		st.Note = note.ES()
	}
	return st
}

// sayCommand es SaidStep para una orden que también lleva palabras.
func sayCommand(title, note, command textos.EntregaAFrase) Step {
	st := SaidStep(command.ES(), title, note)
	st.Said.Command = command
	return st
}

// TitleIn es el título en el idioma de ctx.
func (s Step) TitleIn(ctx context.Context) string {
	if s.Said == nil {
		return s.Title
	}
	return s.Said.Title(ctx)
}

// NoteIn es la explicación en el idioma de ctx. Lo que alguien le haya añadido detrás se conserva.
func (s Step) NoteIn(ctx context.Context) string {
	if s.Said == nil || s.Said.Note == nil {
		return s.Note
	}
	if more, ok := strings.CutPrefix(s.Note, s.Said.Note.ES()); ok {
		return s.Said.Note(ctx) + more
	}
	return s.Note
}

// CommandIn es la orden en el idioma de ctx; la que alguien cambió después sale como está.
func (s Step) CommandIn(ctx context.Context) string {
	if s.Said == nil || s.Said.Command == nil || s.Command != s.Said.Command.ES() {
		return s.Command
	}
	return s.Said.Command(ctx)
}

// Guide son los primeros pasos de un proyecto: cómo trabajar con jig, cómo usar el puente con git (plegado en «¿Vienes de Git?») y, si el proyecto no tiene `jig.toml`,
// el que se sugiere. Los comandos llevan el nombre real del proyecto en jig.
type Guide struct {
	Work   []Step
	Git    []Step
	Config *Config // nil si el proyecto ya tiene jig.toml
}

// Config es el `jig.toml` sugerido para un proyecto que aún no lo tiene.
type Config struct {
	Lang    Lang
	Content string
	Steps   []Step
}

// FirstSteps arma la guía de un proyecto de jigd. `lang` y `hasJigToml` salen de lo que se detectó al importar (o de lo elegido al crear).
// Los comandos asumen la máquina del servidor; con jig abierto por red, «¿Vienes de Git?» es GitNetSteps.
func FirstSteps(jigdProject string, lang Lang, hasJigToml bool) Guide {
	g := Guide{
		Work: []Step{
			sayCommand(textos.EntregaFPasoTerminal.T, textos.EntregaFNotaTerminal.T, textos.EntregaFOrdenTerminal.T),
			sayCommand(textos.EntregaFPasoCarpeta.T, textos.EntregaFNotaEmpezar.T,
				func(ctx context.Context) string { return textos.EntregaFOrdenEmpezar.T(ctx, jigdProject) }),
			SaidStep("jig status", textos.EntregaFPasoMira.T, textos.EntregaFNotaMira.T),
			sayCommand(textos.EntregaFPasoLand.T, textos.EntregaFNotaLand.T, textos.EntregaFOrdenLand.T),
			SaidStep("jig release", textos.EntregaFPasoLiberar.T, nil),
			SaidStep("jig agent-kit install --global", textos.EntregaFPasoKit.T, textos.EntregaFNotaKit.T),
		},
		Git: []Step{
			SaidStep("ln -s ~/.jig/bin/jig /usr/local/bin/git-remote-jig", textos.EntregaFPasoPuente.T, textos.EntregaFNotaPuente.T),
			SaidStep("git clone jig::"+jigdProject, textos.EntregaFPasoClonaGit.T, textos.EntregaFNotaClonaGit.T),
			SaidStep("git push origin main", textos.EntregaFPasoEmpujaGit.T, textos.EntregaFNotaEmpujaGit.T),
		},
	}
	if !hasJigToml {
		c := &Config{Lang: lang, Content: JigToml(lang)}
		c.Steps = []Step{
			sayCommand(textos.EntregaFPasoUnaCarpeta.T, nil,
				func(ctx context.Context) string { return textos.EntregaFOrdenTomlEmpezar.T(ctx, jigdProject) }),
			SaidStep("", textos.EntregaFPasoCreaToml.T, textos.EntregaFNotaCreaToml.T),
			sayCommand(textos.EntregaFPasoEntraCambio.T, nil, textos.EntregaFOrdenTomlLand.T),
		}
		g.Config = c
	}
	return g
}

// JHUpload es `jh subir` a un proyecto que ya existe. Sin --visibilidad, jh no hace la primera subida a uno que no es privado.
func JHUpload(org, slug, visibility string) string {
	cmd := terminalid.Nombre + " subir . --dueno " + ShellWord(org) + " --nombre " + ShellWord(slug)
	if visibility != "private" {
		cmd += " --visibilidad " + ShellWord(visibility)
	}
	return cmd
}

// GitNetSteps es «¿Vienes de Git?» para quien trabaja en otra máquina, donde `git clone jig::` no sirve. Solo vale donde la
// instalación reparte jh.
func GitNetSteps(site, remote, org, slug, visibility string) []Step {
	site, jh := strings.TrimRight(site, "/"), terminalid.Nombre
	return []Step{
		SaidStep("curl -fsSL "+site+"/jh/install.sh | sh",
			func(ctx context.Context) string { return textos.EntregaFPasoInstalaUnaVez.T(ctx, jh) },
			func(ctx context.Context) string { return textos.EntregaFNotaNoEncuentra.T(ctx, jh) }),
		SaidStep(jh+" entrar "+site,
			func(ctx context.Context) string { return textos.EntregaFPasoEntraCon.T(ctx, jh) },
			textos.EntregaFNotaAprobar.T),
		SaidStep("jig login "+ShellWord(remote), textos.EntregaFPasoEntraJig.T,
			func(ctx context.Context) string { return textos.EntregaFNotaJigPath.T(ctx, jh) }),
		SaidStep(JHUpload(org, slug, visibility), textos.EntregaFPasoSubeConfirmaciones.T, textos.EntregaFNotaSubeConfirmaciones.T),
		SaidStep(jh+" bajar . --git --dueno "+ShellWord(org)+" --nombre "+ShellWord(slug), textos.EntregaFPasoBaja.T, textos.EntregaFNotaBaja.T),
	}
}
