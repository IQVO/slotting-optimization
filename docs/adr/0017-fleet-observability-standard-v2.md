# ADR 0017: Fleet observability standard v2

## Status

Accepted (2026-12-25). Additive: no API, event, schema, migration or auth
change. Extends [ADR 0009](./0009-trace-context-crosses-the-outbox.md).

## Context

Only HTTP requests were traced. Postgres, the Kafka consumers, the relay, MCP
and A2A had no spans, log lines carried no trace ids, and several error texts
(CloudEvents decode, Postgres) quote payload or row values.

## Decision

- Every binary logs JSON wrapped with `trace_id`/`span_id` and runs the same
  HTTP chain (`internal/adapters/httpobs`), probes excluded.
- Every pool uses the otelpgx tracer through `adapters/outbound/pgtracing`,
  which removes error messages before they reach a span, and reports pool
  statistics.
- One consumer span per handling attempt, one producer span per published or
  dead-lettered message. A message that already carried a `traceparent` is
  sent naming the producer span; one without is sent unchanged.
- One span per MCP tool call and A2A skill run, with bounded names and a fixed
  status text.
- Logs and spans describe decode, validation and database errors by kind; the
  dead-letter header `x-dlq-error` keeps the cause, except that decode errors
  no longer quote the payload.
- `OTEL_SERVICE_NAME` overrides the built-in service name and the chart sets it
  for every component.

A fitness test fails on an unwrapped JSON log handler or a pool without the
redacting tracer.

## Consequences

The `traceparent` on a relayed or dead-lettered message names the producer span
instead of the request span; the trace id is unchanged. Error log lines carry
less detail; the full cause of a failed outbox row stays in
`outbox_events.last_error`.
