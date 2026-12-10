# Delta for Conversation

Capacidad nueva: camino reactivo (mensaje entrante → respuesta).

## ADDED Requirements

### Requirement: Persistencia previa a la inferencia

El sistema DEBE persistir cada mensaje entrante con su marca de tiempo y canal ANTES de invocar al modelo.

#### Scenario: Mensaje recibido

- GIVEN un mensaje entrante
- WHEN el sistema lo recibe
- THEN se guarda el mensaje con timestamp y canal
- AND recién después se invoca al modelo

#### Scenario: Fallo del proveedor LLM

- GIVEN que el proveedor falla
- WHEN el sistema intenta responder
- THEN el mensaje del usuario sigue persistido
- AND no se envía una respuesta vacía ni parcial

### Requirement: Respuesta persistida

El sistema DEBE persistir cada respuesta saliente con autor `agent` y modo `reactive`.

#### Scenario: Respuesta enviada

- GIVEN una respuesta generada
- WHEN se envía al usuario
- THEN se guarda con autor `agent` y modo `reactive`

### Requirement: Respuestas fuera del cupo proactivo

Las respuestas reactivas NO DEBEN consumir el cupo de mensajes proactivos ni estar sujetas a la ventana horaria.

#### Scenario: Usuario escribe de madrugada

- GIVEN un usuario que escribe a las 03:00
- WHEN el agente responde
- THEN responde con normalidad
- AND el cupo proactivo no cambia

### Requirement: Uso del ensamblador común

El modo reactivo DEBE usar el ensamblador de contexto común e incluir la conversación del día.

#### Scenario: Consulta con contexto del día

- GIVEN una conversación previa el mismo día
- WHEN el usuario pregunta algo
- THEN la respuesta puede referirse a lo hablado antes en el día

### Requirement: Herramientas de tareas disponibles

El modo reactivo DEBE exponer las herramientas de tareas para crear, listar y completar tareas.

#### Scenario: Consulta de tareas por rango

- GIVEN el usuario pregunta "¿qué tareas tengo hasta el viernes?"
- WHEN el agente procesa la consulta
- THEN usa la herramienta de listado con rango de fechas
- AND responde solo con tareas dentro del rango

### Requirement: Recuperación de fallos

Ante un fallo de envío, el sistema DEBE registrar el error y PUEDE reintentar una vez. NO DEBE duplicar el mensaje si el envío ya tuvo éxito.

#### Scenario: Reintento sin duplicado

- GIVEN que el envío falla una vez y luego se reintenta
- WHEN el envío tiene éxito
- THEN el usuario recibe exactamente un mensaje
