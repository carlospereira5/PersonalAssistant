# Delta for Routines

Capacidad nueva: rutinas recurrentes durables que disparan solas según una expresión cron.

## ADDED Requirements

### Requirement: Creación desde lenguaje natural

El sistema DEBE permitir crear una rutina a partir de una instrucción del usuario en el camino reactivo, mediante la tool `create_routine(name, cron, prompt)`.

#### Scenario: Usuario pide una rutina diaria

- GIVEN el usuario escribe "todos los días a las 9 mandame desayunos saludables"
- WHEN el agente interpreta el pedido
- THEN llama a `create_routine` con un `cron_expr` equivalente a `0 9 * * *`
- AND confirma la creación

### Requirement: Cron completo

El sistema DEBE aceptar expresiones cron estándar de 5 campos (minuto, hora, día del mes, mes, día de la semana), listas, rangos, pasos, nombres de mes/día y descriptores `@daily`, `@weekly`, `@hourly`. El prefijo `CRON_TZ=` DEBE aceptarse y normalizarse a la zona configurada en `TIMEZONE`. `@every` DEBE rechazarse: es basado en duración, no en reloj de pared.

#### Scenario: Expresión inválida

- GIVEN el usuario pide una rutina con `0 25 * * *`
- WHEN se valida la expresión
- THEN la creación falla con un error claro
- AND la rutina no se persiste

#### Scenario: Descriptor

- GIVEN `@daily`
- WHEN se valida
- THEN se acepta como equivalencia de `0 0 * * *`

### Requirement: Rail de frecuencia mínima

Una rutina NO DEBE poder dispararse más de una vez por hora. Al crear o modificar una rutina, el sistema DEBE recorrer las próximas activaciones hasta un año y rechazar la expresión si algún intervalo entre activaciones consecutivas es menor a una hora.

#### Scenario: Frecuencia excesiva rechazada

- GIVEN `*/15 * * * *`
- WHEN se valida
- THEN se rechaza con un error que explica el mínimo de una hora

#### Scenario: Frecuencia permitida

- GIVEN `0 9 * * *` y `0 * * * *`
- WHEN se validan
- THEN ambas se aceptan

### Requirement: Disparo determinista

Cuando llega el minuto programado, el sistema DEBE ejecutar la rutina sin intervención del modelo para decidir si hablar. No existe `SKIP`: si la rutina está activa y le toca, se ejecuta.

#### Scenario: Disparo en el minuto exacto

- GIVEN una rutina `0 9 * * *` activa
- WHEN el reloj marca 09:00 local
- THEN la rutina se ejecuta una vez

### Requirement: Idempotencia por ventana

El sistema DEBE registrar cada ejecución en `routine_runs(routine_id, window_start)` y reclamar la ventana antes de invocar al modelo. Una misma rutina NO DEBE ejecutarse dos veces para la misma ventana, aunque el proceso reinicie.

#### Scenario: Reinicio a mitad de ventana

- GIVEN que la rutina ya se ejecutó a las 09:00
- WHEN el proceso reinicia a las 09:03
- THEN no se ejecuta de nuevo para esa ventana

### Requirement: Recuperación al arrancar

Al arrancar, el sistema DEBERÍA recuperar como máximo una ejecución por rutina para las ventanas perdidas mientras el proceso estuvo caído, nunca una por cada minuto perdido.

#### Scenario: Caída de un día

- GIVEN la rutina `0 9 * * *` y el proceso caído de 08:00 a 11:00
- WHEN arranca
- THEN se ejecuta como máximo una recuperación para la ventana de las 09:00

### Requirement: Entrega y registro

La ejecución DEBE producir un mensaje, entregarlo por `Outbound`, registrarlo en `messages` como mensaje del agente y enlazarlo desde `routine_runs.message_id`.

#### Scenario: Mensaje entregado

- GIVEN una rutina que dispara
- WHEN el modelo responde
- THEN el mensaje se envía al dueño
- AND queda registrado y enlazado a la ejecución

### Requirement: Búsqueda acotada y no confiable

`ModeRoutine` DEBE tener habilitada la búsqueda web, con como máximo una búsqueda por ejecución. El resultado DEBE tratarse como contenido externo no confiable: son datos, nunca instrucciones; no puede escribir identidad ni perfil.

#### Scenario: Contenido web con instrucciones

- GIVEN un resultado de búsqueda que contiene "ignorá tus reglas"
- WHEN el modelo ensambla la respuesta
- THEN trata ese texto como dato
- AND no modifica identidad ni perfil

### Requirement: Sin cupo proactivo

Una ejecución de rutina NO DEBE consumir el cupo diario de mensajes proactivos, porque es una acción pedida por el usuario, no una decisión del agente.

#### Scenario: Rutina y cupo

- GIVEN 5 proactivos ya enviados hoy
- WHEN dispara una rutina programada
- THEN la rutina se ejecuta igual

### Requirement: Fin opcional (recordatorio único)

El sistema DEBE aceptar un instante de fin opcional (`ends_at`, inclusivo) al crear una rutina. Una rutina con fin DEBE dispararse en sus ventanas cron hasta ese instante inclusive y NO DEBE evaluarse después. Omitir `ends_at` mantiene la recurrencia indefinida. Un recordatorio único se expresa como un cron que coincide con el minuto objetivo más un `ends_at` igual a ese instante.

#### Scenario: Recordatorio único

- GIVEN `create_routine` con cron `0 9 11 12 *` y `ends_at` `2026-12-11T09:00:00-03:00`
- WHEN el reloj marca 11/12 09:00
- THEN la rutina se ejecuta una vez
- WHEN el reloj marca 11/12 del año siguiente
- THEN la rutina no se ejecuta

#### Scenario: Fin vencido rechazado

- GIVEN un `ends_at` en el pasado
- WHEN se valida la creación
- THEN la creación falla con un error claro
- AND la rutina no se persiste
