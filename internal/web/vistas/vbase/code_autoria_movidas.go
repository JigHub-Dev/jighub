package vbase

// movidasVM es lo que la página dice del código movido.
type movidasVM struct {
	Off  bool     // se pidió sin seguir
	Txs  []uint64 // los cambios que lo movieron
	Note string
}

// movidasHref es la dirección del archivo siguiendo el código movido (ver false) o sin seguirlo (ver true).
func (vm FileVM) MovidasHref(ver bool) string {
	return vm.authorshipHref(vm.Formato.Off, ver)
}
