# Plan: X3 — Checks with unmodified programs

Spec: [2026-12-28-x3-client-checks-design.md](../specs/2026-12-28-x3-client-checks-design.md)
Issue: #32

## Tasks

- [x] Verify MIT licences and pin unmodified PyPI versions for `pysnc==1.2.1` and `pysnow==0.7.17` in `compat/clients/requirements.txt` and `compat/clients/README.md`.
- [x] Add `compat/clients/cmd/runclients/main.go` to boot Servidora over loopback TLS with a temporary `REQUESTS_CA_BUNDLE`, provision admin and non-admin accounts, API tokens, custom table `x_device`, extended table `x_outage`, and access rules, and invoke `pytest`.
- [x] Add `compat/clients/test_pysnc.py` exercising unmodified `pysnc.ServiceNowClient` CRUD, queries, display values, reference traversal, and non-admin access checks.
- [x] Add `compat/clients/test_pysnow.py` exercising unmodified `pysnow.Client` CRUD, `QueryBuilder`, projection, display values, and non-admin access checks.
- [x] Wire the `clients` job into `.github/workflows/ci.yml` and `gate`.
- [x] Format, vet, compile, DCO-check, push `x3-client-checks`, and verify CI.
