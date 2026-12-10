# Delta for Tasks

Capacidad nueva: gestión de tareas con fechas y consultas por rango.

## ADDED Requirements

### Requirement: Creación de tareas

El sistema DEBE permitir crear una tarea con título obligatorio, fecha límite opcional y estado `open` por defecto.

#### Scenario: Tarea con fecha

- GIVEN el usuario dice "recordame llamar al dentista el jueves"
- WHEN el agente crea la tarea
- THEN se guarda con título y fecha límite el jueves
- AND estado `open`

#### Scenario: Tarea sin fecha

- GIVEN el usuario dice "tengo que ordenar el escritorio"
- WHEN el agente crea la tarea
- THEN se guarda sin fecha límite
- AND estado `open`

### Requirement: Consulta por rango de fechas

El sistema DEBE responder consultas filtradas por rango de fechas y por estado. DEBE soportar al menos: hoy, mañana, próximos 7 días y un rango explícito.

#### Scenario: Próximos 7 días

- GIVEN tareas con distintas fechas límite
- WHEN el usuario pregunta por los próximos 7 días
- THEN se listan solo las tareas cuya fecha cae en ese rango
- AND las tareas sin fecha quedan excluidas

#### Scenario: Listado total

- GIVEN tareas con y sin fecha
- WHEN el usuario pide "todas mis tareas"
- THEN se listan todas las tareas abiertas, incluidas las sin fecha

### Requirement: Cierre de tareas

El sistema DEBE permitir marcar una tarea como `done` o `cancelled`. NO DEBE eliminarla por defecto.

#### Scenario: Tarea completada

- GIVEN una tarea abierta
- WHEN el usuario confirma que la hizo
- THEN la tarea pasa a `done`
- AND deja de aparecer en las consultas de pendientes

### Requirement: Detección de vencidas

El sistema DEBE considerar vencida toda tarea con fecha límite pasada y estado `open`.

#### Scenario: Tarea vencida

- GIVEN una tarea abierta con fecha límite ayer
- WHEN se consultan las tareas
- THEN se reporta como vencida
- AND aparece diferenciada de las pendientes futuras

### Requirement: Fechas relativas

El sistema DEBE interpretar fechas relativas en la zona horaria local del usuario.

#### Scenario: "Mañana"

- GIVEN que hoy es lunes y son las 22:00
- WHEN el usuario dice "mañana"
- THEN la fecha resultante es el martes local
- AND no se desplaza por UTC
