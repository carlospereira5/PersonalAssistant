# Delta for Life Diary

Capacidad nueva: registro diario de lo que hizo el usuario.

## ADDED Requirements

### Requirement: Una entrada por día

El sistema DEBE generar exactamente una entrada de diario por día local, a fin del día (por defecto 23:59).

#### Scenario: Cierre normal del día

- GIVEN mensajes registrados durante el día
- WHEN se ejecuta el tick diario
- THEN se crea una entrada para ese día

#### Scenario: Ejecución duplicada

- GIVEN que el tick diario ya corrió hoy
- WHEN se vuelve a ejecutar
- THEN reemplaza la entrada existente
- AND no crea una segunda

### Requirement: Contenido de la entrada

La entrada DEBE contener un resumen cronológico de lo ocurrido, los puntos destacados del día y las referencias a los mensajes de origen.

#### Scenario: Día con actividad

- GIVEN mensajes de la mañana y de la tarde
- WHEN se genera la entrada
- THEN el resumen respeta el orden cronológico
- AND incluye al menos un destacado
- AND referencia los mensajes de origen

#### Scenario: Día sin actividad

- GIVEN un día sin mensajes
- WHEN se ejecuta el tick diario
- THEN no se inventa contenido
- AND la ausencia de actividad queda registrada como tal

### Requirement: Reconstruibilidad

Toda entrada DEBE poder reconstruirse a partir de los mensajes persistidos.

#### Scenario: Regeneración

- GIVEN que la entrada del día fue borrada
- WHEN se regenera desde los mensajes
- THEN el contenido resultante es equivalente en información

### Requirement: Consulta histórica

El sistema DEBE responder preguntas sobre días pasados usando la entrada correspondiente. Si la entrada no existe, DEBE caer a los mensajes crudos.

#### Scenario: "¿Qué hice ayer?"

- GIVEN la entrada de ayer
- WHEN el usuario pregunta qué hizo ayer
- THEN la respuesta se basa en esa entrada

#### Scenario: Entrada faltante

- GIVEN un día sin entrada de diario
- WHEN el usuario pregunta por ese día
- THEN el sistema responde desde los mensajes crudos
- AND advierte que no hay diario consolidado

### Requirement: Ventana del diario

El ensamblado del prompt DEBE incluir los últimos 7 días de diario como parte del contexto personal.

#### Scenario: Contexto semanal

- GIVEN entradas de los últimos 7 días
- WHEN se ensambla el prompt
- THEN el diario de la semana está presente
- AND las entradas más antiguas que 7 días quedan fuera
