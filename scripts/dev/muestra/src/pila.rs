//! Pila genérica con límite de capacidad.

use std::fmt;

#[derive(Debug)]
pub struct Pila<T> {
    items: Vec<T>,
    capacidad: usize,
}

#[derive(Debug, PartialEq)]
pub enum ErrorPila {
    Llena,
    Vacia,
}

impl fmt::Display for ErrorPila {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            ErrorPila::Llena => write!(f, "la pila está llena"),
            ErrorPila::Vacia => write!(f, "la pila está vacía"),
        }
    }
}

impl<T> Pila<T> {
    pub fn nueva(capacidad: usize) -> Self {
        Pila { items: Vec::with_capacity(capacidad), capacidad }
    }

    pub fn apilar(&mut self, valor: T) -> Result<(), ErrorPila> {
        if self.items.len() >= self.capacidad {
            return Err(ErrorPila::Llena);
        }
        self.items.push(valor);
        Ok(())
    }

    pub fn desapilar(&mut self) -> Result<T, ErrorPila> {
        self.items.pop().ok_or(ErrorPila::Vacia)
    }

    pub fn len(&self) -> usize {
        self.items.len()
    }
}

#[cfg(test)]
mod pruebas {
    use super::*;

    #[test]
    fn respeta_la_capacidad() {
        let mut p = Pila::nueva(1);
        assert_eq!(p.apilar(1), Ok(()));
        assert_eq!(p.apilar(2), Err(ErrorPila::Llena));
    }
}
