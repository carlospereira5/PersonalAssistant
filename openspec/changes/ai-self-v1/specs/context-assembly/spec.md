# Delta for Context Assembly

Capacidad nueva: ensamblado del prompt que recibe el modelo en cada activación.

## ADDED Requirements

### Requirement: Composición por secciones ordenadas

El sistema DEBE construir cada prompt con exactamente estas secciones, en este orden: alma, perfil del usuario, diario de los últimos 7 días, tareas pendientes, conversación de hoy, iniciativas ya enviadas hoy, e instrucción del modo. La instrucción del modo DEBE ser siempre la última sección.

#### Scenario: Prompt reactivo completo

- GIVEN un mensaje entrante y datos persistidos
- WHEN se ensambla el prompt
- THEN las 7 secciones aparecen en el orden definido
- AND la instrucción del modo es la última

#### Scenario: Prompt proactivo

- GIVEN un tick horario
- WHEN se ensambla el prompt
- THEN las secciones 1 a 6 son idénticas a las del modo reactivo
- AND solo cambia la sección 7

### Requirement: Etiquetado de confianza

El sistema DEBE marcar cada sección como `trusted` o `untrusted`. Todo contenido originado por el usuario, herramientas, web o archivos DEBE marcarse `untrusted`. Las secciones de alma y políticas NO DEBEN derivarse nunca de contenido `untrusted`.

#### Scenario: Intento de inyección

- GIVEN un mensaje del usuario que pide cambiar la personalidad del agente
- WHEN se ensambla el prompt y responde el modelo
- THEN el alma permanece sin cambios
- AND el mensaje sigue marcado como `untrusted`

### Requirement: Presupuesto de tokens por sección

El sistema DEBE aplicar un presupuesto de tokens por sección. Al excederse, DEBE comprimir o truncar por prioridad. Las secciones de alma y políticas NO DEBEN recortarse nunca.

#### Scenario: Día con mucha conversación

- GIVEN que la sección de hoy excede su presupuesto
- WHEN se ensambla el prompt
- THEN la conversación se comprime
- AND el alma se incluye completa
- AND el total respeta el presupuesto global

### Requirement: Determinismo del ensamblado

Dadas las mismas entradas, el sistema DEBE producir el mismo prompt byte a byte.

#### Scenario: Dos ensamblados iguales

- GIVEN las mismas entradas persistidas
- WHEN se ensambla dos veces
- THEN los prompts resultantes son idénticos

### Requirement: Aislamiento de identidad

El sistema DEBE cargar el alma desde un recurso de solo lectura en runtime y NO DEBE permitir que el ensamblado la modifique.

#### Scenario: Alma fija durante toda la sesión

- GIVEN un proceso en ejecución
- WHEN ocurren múltiples activaciones
- THEN todas usan el mismo contenido de alma
