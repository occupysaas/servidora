# Unmodified Client Compatibility Checks

This directory runs unmodified, permissively-licensed open-source ServiceNow
Table API clients directly against a live Servidora server over loopback HTTPS.

## Clients covered

| Package | Version | Licence | Upstream |
|---|---|---|---|
| `pysnc` | `1.2.1` | MIT | https://github.com/ServiceNow/PySNC |
| `pysnow` | `0.7.17` | MIT | https://github.com/rbw/pysnow |

## Running locally

Requires PostgreSQL 18 (`SERVIDORA_TEST_DATABASE_URL`), Go, and a Python virtual
environment with `requirements.txt` installed:

```bash
python3 -m venv .venv-clients
.venv-clients/bin/pip install -r compat/clients/requirements.txt
SERVIDORA_TEST_DATABASE_URL=postgres://postgres:secret@127.0.0.1:5432/postgres \
  PYTEST=.venv-clients/bin/pytest \
  go run ./compat/clients/cmd/runclients
```
