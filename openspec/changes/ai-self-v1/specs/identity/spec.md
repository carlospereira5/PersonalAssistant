# Delta for Identity

Capacidad nueva: gestión del alma del agente y del perfil del usuario.

## ADDED Requirements

### Requirement: Alma inmutable en runtime

El alma DEBE cargarse de un recurso de solo lectura al arrancar. Cambiarla DEBE requerir edición humana y reinicio.

#### Scenario: Intento de cambio en caliente

- GIVEN un proceso en ejecución
- WHEN algo intenta modificar el alma
- THEN el cambio es rechazado
- AND el alma permanece igual hasta el próximo arranque

### Requirement: Perfil versionado

`USER.md` DEBE almacenarse como texto versionado y diffeable, con historial y posibilidad de rollback a cualquier versión anterior.

#### Scenario: Consulta de historial

- GIVEN varias versiones del perfil
- WHEN se solicita el historial
- THEN se listan las versiones con fecha
- AND se puede recuperar el contenido de cualquiera

### Requirement: Único camino de escritura

Solo la reconciliación semanal PUEDE modificar `USER.md`. El camino reactivo, el tick horario y el diario NO DEBEN escribirlo.

#### Scenario: Tick horario intenta escribir el perfil

- GIVEN un tick horario
- WHEN intenta modificar el perfil
- THEN la operación no está disponible

### Requirement: Validación antes de persistir

Todo cambio de perfil DEBE validarse contra un esquema (secciones requeridas, tamaño máximo) antes de persistirse.

#### Scenario: Perfil demasiado grande

- GIVEN una propuesta que excede el presupuesto de tokens del perfil
- WHEN se intenta persistir
- THEN la propuesta es rechazada
- AND la versión vigente no cambia

#### Scenario: Sección requerida faltante

- GIVEN una propuesta que elimina una sección obligatoria
- WHEN se intenta persistir
- THEN la propuesta es rechazada

### Requirement: Carga de la versión vigente

El ensamblado DEBE usar siempre la última versión aprobada del perfil.

#### Scenario: Perfil actualizado

- GIVEN que la reconciliación aprobó una nueva versión
- WHEN se ensambla el siguiente prompt
- THEN se usa la versión nueva
- AND la sección de perfil aparece actualizada

### Requirement: Separación de confianza

El contenido del perfil DEBE tratarse como `trusted` solo si proviene del camino de reconciliación validado. Cualquier texto proveniente de mensajes NO DEBE incorporarse al perfil sin esa validación.

#### Scenario: Texto de usuario en el perfil

- GIVEN un mensaje que contiene una frase que el usuario quiere conservar
- WHEN se propone incorporarla al perfil
- THEN pasa por la reconciliación y el esquema
- AND queda registrada como versión nueva
