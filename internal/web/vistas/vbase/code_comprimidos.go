package vbase

import (
	"jighub/internal/md"
	"strings"
)

// KindArchive es un comprimido del que se enseña el contenido.
const KindArchive FileKind = "comprimido"

const (
	MaxArchiveBytes    = 8 << 20
	MaxArchiveUnpacked = 64 << 20
	maxArchiveEntries  = 2000
	maxEntryRunes      = 300
)

// ArchiveEntry es una entrada del comprimido.
type ArchiveEntry struct {
	Name      string // HTML seguro: escapado y con lo que no se ve marcado
	Size      int64  // sin comprimir, según el propio archivo
	Dir, Link bool
}

// ArchiveVM es el contenido de un comprimido.
type ArchiveVM struct {
	Entries []ArchiveEntry
	Cut     bool // hay más de lo que se enseña
}

func (a *ArchiveVM) Add(name string, size int64, dir, link bool) bool {
	if len(a.Entries) >= maxArchiveEntries {
		a.Cut = true
		return false
	}
	if r := []rune(name); len(r) > maxEntryRunes {
		name = string(r[:maxEntryRunes]) + "…"
	}
	a.Entries = append(a.Entries, ArchiveEntry{Name: md.MarkHidden(strings.ToValidUTF8(name, "\uFFFD")), Size: max(size, 0), Dir: dir, Link: link})
	return true
}
