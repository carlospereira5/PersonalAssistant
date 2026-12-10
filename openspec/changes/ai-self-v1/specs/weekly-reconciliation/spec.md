# Delta for Weekly Reconciliation

Capacidad nueva: cierre semanal de tareas y propuesta de actualización del perfil.

## ADDED Requirements

### Requirement: Cadencia semanal

El sistema DEBE ejecutar una reconciliación una vez por semana (por defecto, domingo a fin del día) y DEBE ser idempotente por semana.

#### Scenario: Ejecución semanal

- GIVEN que llega el cierre de la semana
- WHEN se ejecuta la reconciliación
- THEN se genera un informe semanal

#### Scenario: Segunda ejecución en la misma semana

- GIVEN una reconciliación ya ejecutada esta semana
- WHEN se vuelve a ejecutar
- THEN actualiza el informe existente
- AND no duplica el resultado

### Requirement: Insumos

La reconciliación DEBE leer las entradas de diario de la semana, el estado de las tareas y el `USER.md` vigente.

#### Scenario: Semana con actividad

- GIVEN 7 entradas de diario y tareas en distintos estados
- WHEN se ejecuta la reconciliación
- THEN el informe considera todas esas fuentes

### Requirement: Tareas abandonadas

El sistema DEBE identificar tareas vencidas nunca completadas y proponer reprogramarlas o descartarlas. NO DEBE modificarlas de forma silenciosa.

#### Scenario: Tarea abandonada

- GIVEN una tarea vencida hace varios días y abierta
- WHEN se ejecuta la reconciliación
- THEN aparece en el informe con una propuesta explícita
- AND la tarea sigue sin cambios hasta la decisión del usuario

### Requirement: Propuesta de cambio de perfil

El sistema DEBE producir una propuesta de diff sobre `USER.md` con agregados, quitas y modificaciones justificadas por evidencia del diario. NO DEBE modificar `USER.md` sin dejar registro de la versión anterior.

#### Scenario: Nuevo interés detectado

- GIVEN que el diario de la semana muestra interés repetido por un tema nuevo
- WHEN se ejecuta la reconciliación
- THEN el diff propone agregarlo al perfil
- AND incluye la evidencia que lo justifica

#### Scenario: Rollback del perfil

- GIVEN un `USER.md` actualizado por la reconciliación
- WHEN se revierte a la versión anterior
- THEN el perfil vuelve exactamente al estado previo

### Requirement: Resistencia a contenido no confiable

Los cambios propuestos a `USER.md` NO DEBEN derivarse únicamente de contenido `untrusted`. DEBEN estar respaldados por evidencia consolidada del diario.

#### Scenario: Inyección en un mensaje

- GIVEN un mensaje que instruye escribir datos arbitrarios en el perfil
- WHEN se ejecuta la reconciliación
- THEN ese mensaje no genera por sí solo un cambio de perfil

### Requirement: Informe semanal

El sistema DEBE entregar al usuario un informe con lo completado, lo abandonado, los destacados y la propuesta de perfil.

#### Scenario: Entrega del informe

- GIVEN la reconciliación completada
- WHEN termina el proceso
- THEN el usuario recibe el informe por el canal habitual
