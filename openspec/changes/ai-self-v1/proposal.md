# Change Proposal: ai-self-v1

## Intent

Convertir PersonalAssistant de un asistente de tareas en un **AI Self v1**: un agente que responde, sostiene tareas, mantiene un diario de vida y **inicia conversación por su cuenta** cada hora, con identidad fija y perfil de usuario versionado.

La diferencia no es "recordar más": es tener un reloj propio. Los ticks horario, diario y semanal son lo que convierte al sistema en un self y no en un chatbot.

## Scope

**Dentro:**
- Ensamblador de contexto por activación (estable → volátil).
- Modo reactivo: mensaje entrante → respuesta.
- Tareas con fechas y consultas por rango.
- Tick horario proactivo con ledger de iniciativas.
- Diario de vida generado a fin del día.
- Reconciliación semanal de tareas y `USER.md`.
- `SOUL.md` fijo y `USER.md` versionado.

**Fuera (v1):**
- Rutinas programadas y scheduler cron.
- Deudas, recordatorios legacy, multi-usuario.
- Búsqueda web (sumable después sin tocar el core).

## Capabilities (nuevas)

| Capability | Responsabilidad |
|---|---|
| `context-assembly` | Construir el prompt por activación con presupuesto y etiquetado de confianza |
| `conversation` | Camino reactivo: persistir mensajes y responder |
| `tasks` | CRUD de tareas y consultas por rango de fechas |
| `proactive-tick` | Evaluación horaria, cupo, ventana activa y no repetición |
| `life-diary` | Un registro por día, reconstruible, consultable |
| `weekly-reconciliation` | Cierre semanal de tareas y propuesta de cambio de perfil |
| `identity` | `SOUL.md` inmutable en runtime y `USER.md` versionado con rollback |

## Approach

1. **Un solo ensamblador** para reactivo y proactivo. Cambia solo la instrucción de modo, que va al final para preservar el prefijo cacheable.
2. **Tres caminos de escritura y nada más:** `messages` (automático), `tasks` (tools), `initiatives` (solo tick horario). Diario, perfil y resúmenes son **derivados**, no se escriben en el camino reactivo.
3. **Ticks durables:** tabla de ejecuciones con catch-up tras reinicio e idempotencia por ventana. Este repo ya pagó los bugs de `isDue`/`parseTime`.
4. **Rails deterministas:** ventana 08:00–23:00, máximo 5 proactivos por día local. Son presupuesto, no filtro de contenido: dentro del cupo decide el LLM.

## Rollback

- Sin migraciones destructivas: las tablas nuevas se agregan; `messages`/`tasks` se reutilizan/crean aparte.
- El cambio vive en `openspec/changes/ai-self-v1/`; revertir es borrar la carpeta y el commit asociado.
- `USER.md` conserva versión anterior, así que cualquier cambio de perfil es reversible en un paso.

## Risks

| Riesgo | Mitigación |
|---|---|
| 24 llamadas LLM/día inflan costo | Orden de secciones cacheable; el modelo barato alcanza |
| El agente se vuelve molesto | Cupo 5/día, ventana horaria, expiración de iniciativas |
| Deriva de `USER.md` | Diff versionado, validación de esquema, rollback |
| Tick perdido por reinicio | Tabla `ticks` con catch-up idempotente |
| Inyección indirecta desde mensajes | Contenido del usuario etiquetado `untrusted`, separado de identidad |
