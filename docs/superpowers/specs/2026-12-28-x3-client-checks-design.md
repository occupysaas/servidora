# X3: Checks with unmodified programs

Status: ready for review (2026-12-28).

## Goal

Run unmodified, permissively-licensed open-source ServiceNow Table API clients
directly against Servidora in CI so regressions in real-world client
compatibility fail pull requests immediately.

## Decisions

### Clients selected (licence-checked)

| Client | Version | Source | Licence |
|---|---|---|---|
| `pysnc` | `1.2.1` | `github.com/ServiceNow/PySNC` (PyPI `pysnc`) | MIT |
| `pysnow` | `0.7.17` | `github.com/rbw/pysnow` (PyPI `pysnow`) | MIT |

Both packages are OSI-approved MIT licensed (permitted by `CLEAN_ROOM.md`),
require no paid connectors, and are installed unmodified from PyPI in CI.

### Loopback HTTPS harness without weakening TLS

`pysnc` requires an `https://` instance URL and rejects plain `http://`. Rather
than patching `pysnc` or disabling certificate verification, the Go harness
(`compat/clients/cmd/runclients`) starts Servidora's real `server.New` handler
on a loopback `httptest.NewTLSServer`, writes its ephemeral self-signed CA
certificate to a temporary PEM file, and passes `REQUESTS_CA_BUNDLE` to `pytest`.
Both `pysnc` and `pysnow` therefore verify real TLS end-to-end against Servidora
unmodified.

### What is checked

For both `pysnc` and `pysnow`:

- Full CRUD (`POST`, `GET`, `PUT`/`PATCH`, `DELETE`) on built-in `task`, a
  custom table (`x_device`), and an extended table (`x_outage` extending `task`
  with `numberPrefix: "OUT"`).
- Encoded queries (`add_query`, `add_encoded_query`, `QueryBuilder`), sorting,
  field projection (`sysparm_fields`), pagination (`sysparm_limit`), and display
  values (`sysparm_display_value`).
- Reference traversal across custom tables (`x_outage.device.tag`).
- Access control with a non-admin account: verifies read rules filter
  restricted rows (`retired=false`) and unauthorized writes/reads are rejected.

## Checks

- CI job `clients` runs in parallel with `go`, `web`, `browser`, and `image`,
  and `gate` requires it.
- Runs well under the 15-minute CI job limit.
