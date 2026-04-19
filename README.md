# tars-examples-foo

> ⚠️ **Intentionally broken.** This repo is a dogfooding target for [TARS](https://github.com/devlikebear/tars). It ships a tiny Go HTTP API with **deliberately seeded bugs** so TARS skills (`log-watcher`, `github-ops`, and later `log-anomaly-detect` / `fix-and-pr`) have something real to detect, file issues against, and attempt to fix. Do not use this code for anything else.

## What's inside

- Go 1.22+ `net/http` API for a minimal todo CRUD backed by SQLite (`modernc.org/sqlite`, pure-Go driver).
- JSON-structured logs to stdout via `slog` — keys: `ts`, `level`, `msg`, plus request context.
- Dockerfile + `docker-compose.yml`. Container name: `tars-examples-foo`.

## Endpoints

| Method | Path           | What it does                             |
|--------|----------------|------------------------------------------|
| GET    | `/health`      | Always 200, `{"ok":true}`                |
| GET    | `/todos`       | List all todos                           |
| POST   | `/todos`       | Create a todo (JSON body `{title}`)      |
| GET    | `/todos/{id}`  | Fetch one todo                           |
| PUT    | `/todos/{id}`  | Update title and/or done                 |
| DELETE | `/todos/{id}`  | Remove a todo                            |
| POST   | `/bug/panic`   | Intentionally panics with a nil deref    |
| POST   | `/bug/bad`     | Accepts malformed JSON, panics on access |

## Seeded bugs

Three classes, all observable in stdout logs:

1. **Nil-pointer dereference** on `POST /bug/panic` — the handler dereferences an uninitialised pointer after logging "entering handler".
2. **Panic on malformed input** on `POST /bug/bad` — decodes into a map, then indexes a nested key without checking presence.
3. **SQLite write-lock race** on concurrent `PUT /todos/{id}` — the handler reads, sleeps briefly, then writes, without transaction wrapping. Two concurrent updates to the same id produce `database is locked` errors under load.

Each is intentional. Do not "fix" them in this repo — the fix comes from TARS via `github-ops` + a draft PR.

## Run

```bash
docker compose up --build
curl http://localhost:8080/health                              # expect {"ok":true}
curl -X POST http://localhost:8080/todos -d '{"title":"buy milk"}' -H 'content-type: application/json'
curl -X POST http://localhost:8080/bug/panic                   # watch the error log
```

Logs look like:

```
{"ts":"2026-04-19T12:34:56Z","level":"INFO","msg":"listening","addr":":8080"}
{"ts":"2026-04-19T12:35:02Z","level":"ERROR","msg":"panic recovered","error":"runtime error: invalid memory address or nil pointer dereference","path":"/bug/panic"}
```

## Trigger the bugs

```bash
# Panic
curl -X POST http://localhost:8080/bug/panic

# Malformed input
curl -X POST http://localhost:8080/bug/bad -H 'content-type: application/json' -d '{"a":{}}'

# Concurrent PUT race
curl -X POST http://localhost:8080/todos -d '{"title":"race"}' -H 'content-type: application/json'
# then in two shells, simultaneously:
curl -X PUT http://localhost:8080/todos/1 -d '{"title":"A"}' -H 'content-type: application/json'
curl -X PUT http://localhost:8080/todos/1 -d '{"title":"B"}' -H 'content-type: application/json'
```

## License

MIT — but again, this is demo-only bad code.
