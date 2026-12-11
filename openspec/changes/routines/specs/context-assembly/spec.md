# Delta for Context Assembly

Cambio sobre la capacidad existente: se agrega un modo de activación para rutinas.

## ADDED Requirements

### Requirement: Modo de rutina

El ensamblador DEBE soportar un modo `routine` que conserva las siete secciones y su orden. El *brief* de la rutina (nombre e instrucción del usuario) DEBE viajar en la sección `mode`, que sigue siendo la última.

#### Scenario: Prompt de rutina

- GIVEN una rutina con instrucción "recomendaciones de desayunos saludables"
- WHEN se ensambla su prompt
- THEN las secciones 1 a 6 son idénticas a las del modo activo correspondiente
- AND la sección `mode` contiene el brief de la rutina y la instrucción de búsqueda
- AND `mode` es la última sección

### Requirement: Sobrecarga con brief

El ensamblador DEBE exponer un punto de entrada que reciba el brief de la rutina sin alterar la firma usada por los modos existentes.

#### Scenario: Modos existentes intactos

- GIVEN los modos reactivo, proactivo, diario y semanal
- WHEN se ensamblan
- THEN no reciben brief y su salida no cambia
