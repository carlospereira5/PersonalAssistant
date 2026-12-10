# Delta for Proactive Tick

Capacidad nueva: evaluación horaria que decide si el agente inicia conversación.

## ADDED Requirements

### Requirement: Cadencia horaria

El sistema DEBE ejecutar una evaluación proactiva una vez por hora dentro de la ventana activa.

#### Scenario: Tick dentro de ventana

- GIVEN que son las 15:00
- WHEN se cumple la hora
- THEN se ejecuta una evaluación proactiva

#### Scenario: Tick fuera de ventana

- GIVEN que son las 04:00
- WHEN se cumple la hora
- THEN no se envía ningún mensaje proactivo

### Requirement: Decisión del modelo

La decisión de enviar o no DEBE tomarla el LLM. Ningún filtro determinista de relevancia DEBE impedir la llamada mientras haya cupo.

#### Scenario: El modelo decide no hablar

- GIVEN un tick con cupo disponible
- WHEN el modelo considera que no hay nada relevante
- THEN no se envía mensaje
- AND la evaluación queda registrada

### Requirement: Insumos del tick

El tick DEBE recibir: hora actual, tiempo desde el último mensaje del usuario, hilos abiertos de hoy, tareas que vencen en menos de 48 horas e iniciativas ya enviadas hoy.

#### Scenario: Seguimiento de un plan

- GIVEN que hace una hora el usuario dijo "voy a salir a trotar"
- WHEN corre el tick
- THEN el insumo incluye ese hilo abierto
- AND el modelo puede preguntar si fue a trotar

### Requirement: Cupo diario

El sistema DEBE limitar los mensajes proactivos a 5 por día local. Al alcanzar el cupo, el tick NO DEBE invocar al modelo.

#### Scenario: Cupo agotado

- GIVEN 5 proactivos ya enviados hoy
- WHEN se cumple la siguiente hora
- THEN no se llama al LLM
- AND no se envía nada

### Requirement: Registro de iniciativas

El sistema DEBE registrar cada proactivo enviado con hora, tema y estado. El tick DEBE recibir ese registro para no repetirse.

#### Scenario: Evitar repetición

- GIVEN que hoy ya preguntó por el trote
- WHEN corre un tick posterior
- THEN no vuelve a preguntar por el trote el mismo día

### Requirement: Expiración de preguntas sin respuesta

Una iniciativa sin respuesta DEBE expirar a las 24 horas y NO DEBE volver a preguntarse.

#### Scenario: Pregunta ignorada

- GIVEN un proactivo enviado ayer sin respuesta
- WHEN corre el tick de hoy
- THEN esa iniciativa figura como expirada
- AND no se repite

### Requirement: Espaciamiento ante silencio

Si el usuario no respondió a las últimas 3 iniciativas, el sistema DEBERÍA reducir la proactividad hasta que el usuario vuelva a escribir.

#### Scenario: Usuario ausente

- GIVEN 3 proactivos consecutivos sin respuesta
- WHEN corre el tick
- THEN el sistema puede abstenerse de enviar aunque tenga cupo

### Requirement: Durabilidad e idempotencia

Un tick perdido por reinicio DEBE recuperarse al arrancar, y la ejecución DEBE ser idempotente por ventana horaria.

#### Scenario: Reinicio a mitad del día

- GIVEN que el proceso estuvo caído de 10:00 a 13:00
- WHEN vuelve a arrancar
- THEN se ejecuta como máximo una evaluación de recuperación
- AND no se envían múltiples mensajes por la misma hora
