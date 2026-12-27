//go:build !linux

package gitsandbox

import "errors"

// confine solo existe en Linux: fuera de él el servicio aislado no corre git.
func confine([]string) error { return errors.New("el git aislado solo funciona en Linux") } // idioma: no (error técnico: registro)
