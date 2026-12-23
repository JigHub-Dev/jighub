package terminal

// Las órdenes de comunidad, cada área en su archivo.

import "slices"

func ordenesComunidad() []orden {
	return slices.Concat(ordenesReacciones(), ordenesEnlaces(), ordenesColecciones(), ordenesPerfil(), ordenesExplorar(), ordenesOrgPagina(), ordenesTemas(), ordenesSeguir(), ordenesSeguidores(), ordenesVigilancias(), ordenesDerivadosLista(), ordenesCita(), ordenesRelacionAutor(), ordenesPresentacion(), ordenesApartar(), ordenesEnviado(), ordenesPideAyuda(), ordenesListasAjenas(), []orden{ordenProyectoAnuncio})
}
