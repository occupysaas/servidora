# X1: More compatible APIs — Implementation Plan

1. [x] Add migration `internal/store/migrations/0025_compat_apis.sql` defining `compat_import_set_seq`, `compat_import_rows`, and `compat_catalog_cart`.
2. [x] Export reusable S5 attachment validation/permission helpers from `internal/journal` without changing S5 behavior.
3. [x] Extend `internal/records` to share the `/api/now/` version-stripping sub-mux with `internal/compat`, export `Refuse`, `RequestedPath`, `PermitSQL`, `Summary`, and implement `Aggregate` in `internal/records/aggregate.go`.
4. [x] Extract `Place` and `ValidateItemAnswers` in `internal/requests` so Q2/Q3 request creation is shared between `/api/servidora/1/requests` and `/api/sn_sc/servicecatalog/*`.
5. [x] Implement `internal/compat`:
   - `compat.go`: `Service`, `/api/now` and `/api/sn_sc` route registration, auth/Accept middleware, pagination `Link` helper.
   - `attachment.go`: Attachment API (`GET`, `POST /file`, `POST /upload`, `GET /{sys_id}`, `GET /{sys_id}/file`, `DELETE /{sys_id}`).
   - `aggregate.go`: Aggregate API (`GET /api/now/stats/{table}`).
   - `importset.go`: Import Set API (`POST /api/now/import/{table}`, `POST /api/now/import/{table}/insertMultiple`, `GET /api/now/import/{table}/{sys_id}`).
   - `catalog.go`: Service Catalog API (`catalogs`, `categories`, `items`, `order_now`, `add_to_cart`, `cart`, `submit_order`, `empty`).
   - `compat_test.go`: unit tests for parsers and validators.
6. [x] Wire `internal/compat` in `internal/server/server.go`, include `../compat/*.go` in `internal/server/server_test.go` (`declared`), and add every operation and schema with public source provenance to `api/openapi.json`.
7. [x] Write comprehensive integration tests in `internal/server/compat_test.go` covering happy paths, edge cases, versioned paths, and strict negative ACL/isolation checks.
8. [x] Extend `compat/clients/test_pysnc.py` and `compat/clients/test_pysnow.py` to exercise unmodified client calls against the new Attachment, Aggregate, and Import Set endpoints.
9. [x] Document sources, decisions, and known gaps in `docs/compat/more-apis.md`, `docs/compat/decisions.md`, and `docs/known-gaps.md`.
10. [x] Verify locally: `gofmt -l .`, `go vet ./...`, `go test -race -count=1 ./...`, unmodified Python client tests via `go run ./compat/clients/cmd/runclients`, and `./scripts/check-dco.sh origin/main HEAD`.
