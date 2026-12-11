# ROADMAP

> Estado real del proyecto, no aspiraciones. Si algo no está verificado, dice "sin verificar".

Última actualización: 2026-12-10.

---

## Estado actual

`v1` del AI Self implementada de punta a punta en código, más el change `routines` (fases 1–5): 14 paquetes, 154 tests en verde, `go build ./...` limpio.

**Sin verificar**: el ciclo real contra WhatsApp y contra un proveedor de modelos (no hay credenciales en el entorno de desarrollo). Los tests usan SQLite real y dobles para el modelo y el canal. Las rutinas validan cron real con `robfig/cron`, pero su disparo contra un proveedor y WhatsApp real sigue sin verificar.

---

## Qué está construido

| Capa | Estado | Qué hace |
|---|---|---|
| `whatsapp/` | Listo | Canal puro: QR, sesión persistida, filtro de remitentes, notas de voz, texto saliente, `OnReady` |
| `agent/llm` | Listo | `Completion` stateless + conversión de tools; `Transcribe` para voz |
| `agent/assembly` | Listo | Siete secciones, tags de confianza, presupuestos, señales proactivas |
| `agent` | Listo | Harness reactivo, registro de tools, loop acotado, entrega |
| `agent/*_tools.go` | Listo | `create_task`, `list_tasks`, `update_task_status`, `recall_day`, `remember` |
| `agent/routines_tools.go` | Listo | `create_routine`, `list_routines`, `delete_routine` |
| `internal/services/profile` | Listo | Único writer de `USER.md`: versiona el contenido reemplazado antes de escribir. Lo usan el tick semanal y `remember`. |
| `internal/db` | Listo | Esquema STRICT v1→v2, siete repos, una conexión, WAL |
| `internal/files` | Listo | `USER.md`/`SOUL.md` atómicos, KV del canal |
| `internal/services/proactive` | Listo | Ventana 08–23, cupo 5, expiración 24 h, guard de tema |
| `internal/services/routines` | Listo | Cron completo, rail de 1 h, disparo determinista sin cupo, catch-up de una ventana |
| `internal/services/journal` | Listo | Cierre diario regenerable, reconciliación semanal, rollback de perfil |
| `internal/services/schedule` | Listo | Cron lógico, tick de rutinas por minuto y catch-up de arranque |
| `cmd/assistant` | Listo | Cableado, ticker de un minuto, `Outbound` con fallback |

---

## Cómo correrlo

```bash
export OPENAI_API_KEY=...          # requerida
export OPENAI_BASE_URL=...         # opcional (OpenRouter, Gemini, etc.)
export OPENAI_MODEL=...            # opcional, default gpt-4o-mini
export ALLOWED_NUMBERS=54911...    # recomendado en producción
export TIMEZONE=America/Argentina/Buenos_Aires

go run ./cmd/assistant
```

Primer arranque: imprime un QR en la terminal. Escanealo con WhatsApp. La sesión queda en `WHATSAPP_DB_PATH`.

---

## Próximos pasos

1. **Prueba real de punta a punta.** Validar tool calling con el modelo elegido: no todos los proveedores compatibles respetan `tool_calls` ni el `SKIP` textual del modo proactivo.
2. **Modelo y temperatura por modo.** Hoy hay una sola temperatura por servicio. El tick podría usar un modelo más barato; el diseño ya lo dejó como pregunta abierta.
3. **Backfill del diario.** El catch-up cierra solo ayer. Si el proceso estuvo caído tres días, los anteriores quedan sin entrada hasta que alguien llame a `Regenerate`. Evaluar un backfill acotado al arrancar.
4. **Rollback de perfil accesible.** `Weekly.Rollback` existe y está testeado, pero no hay tool ni comando que lo dispare. Es el siguiente candidato natural.
5. **Métricas de costo.** Los tokens por llamada se loguean en `debug`. Si el sistema empieza a costar, conviene un contador diario.

---

## Deudas conocidas

| Deuda | Impacto | Nota |
|---|---|---|
| `whatsapp/` sin tests | Medio | Requiere mockear whatsmeow; el resto del sistema está cubierto |
| `agent/llm/*_synthesizer.go` sin uso | Bajo | TTS no está en el alcance de v1; borrar o cablear a futuro |
| Reintento del tick horario ante fallo de envío | Bajo | Un fallo de envío deja la ventana disponible: el modelo puede proponer otro tema en la misma hora |
| Ventana de gracia de 5 min para el cierre diario | Bajo | Si el proceso arranca a las 00:06, el día anterior queda sin cierre hasta un `Regenerate` |

---

## Decisiones abiertas

- **Timezone por defecto.** Hoy: `TIMEZONE` o la zona del host. Un host en UTC mueve todos los límites del día. Se loguea al arrancar para que sea visible.
- **¿El modelo proactivo debe ser distinto del reactivo?** No implementado; el diseño lo permite por configuración de servicio.
- **¿Cuánto vive `user_profile_versions`?** Sin poda. Con un cambio semanal son ~52 filas al año.

---

## Historial

| Fecha | Hito |
|---|---|
| 2026-05-13 | Arquitectura anterior (Aria, módulos). Descartada. |
| 2026-12-10 | Reset a greenfield; fases 1–5 completas: store, prompt, harness, ticks, cableado. |
| 2026-12-10 | Poda del camino stateful (`Session`, `retrySession`): la suite pasó de 12 s a 0.3 s. |
| 2026-12-10 | whatsmeow a `20261209` (WhatsApp rechazaba el cliente con 405); verificado el login real. |
| 2026-12-10 | Tope de salida por modo (`max_tokens`): sin él OpenRouter pre-autorizaba el peor caso y devolvía 402. |
| 2026-12-10 | Búsqueda web como server tool de OpenRouter, solo en reactivo y con el resultado tratado como no confiable. |
| 2026-12-10 | Cuarta ruta de escritura `remember`: memoria explícita del usuario escrita al instante y versionada por `profile.Store`. `SOUL.md` deja de afirmar que la conversación de hoy es memoria durable. |
| 2026-12-10 | Quinta ruta de escritura `routines`: cron completo con rail de 1 h, disparo determinista sin cupo y búsqueda web acotada; ledger `routine_runs` y catch-up de una ventana por rutina. |
