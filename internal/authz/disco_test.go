package authz

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoLlenoSigueAlArchivo(t *testing.T) {
	t.Cleanup(func() { WatchDiskFile("") })
	dir := t.TempDir()
	flag := filepath.Join(dir, "disco-lleno")

	WatchDiskFile("")
	if DiskFull() {
		t.Fatal("sin archivo configurado no hay freno")
	}
	WatchDiskFile(flag)
	if DiskFull() {
		t.Fatal("el archivo no existe")
	}
	if err := os.WriteFile(flag, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if DiskFull() {
		t.Fatal("hasta la siguiente mirada vale la anterior")
	}
	look := func() { disk.Load().look() } // lo que hace la tarea de fondo
	look()
	if !DiskFull() {
		t.Fatal("con el archivo puesto hay freno")
	}
	if err := os.Remove(flag); err != nil {
		t.Fatal(err)
	}
	look()
	if DiskFull() {
		t.Fatal("al borrarlo vuelve solo")
	}

	// Un fallo que no es «no existe» (la ruta atraviesa un archivo) frena: no se sabe si hay sitio.
	file := filepath.Join(dir, "archivo")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	WatchDiskFile(filepath.Join(file, "disco-lleno"))
	if !DiskFull() {
		t.Fatal("un stat que falla tiene que frenar")
	}
}
