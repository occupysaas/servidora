# S5: Comments, work notes and files — implementation plan

1. [x] Add migration `internal/store/migrations/0018_attachments.sql` creating `record_attachments`, `record_attachment_data`, and index `journal_entries_record_id`.
2. [x] Update `internal/records/write.go` (`erase`) so deleting a record also removes its rows from `record_attachments` (cascading to `record_attachment_data`).
3. [x] Implement `internal/journal` (`journal.go`, `files.go`, `files_test.go`) with full journal listing/pagination/posting, file upload/download/delete, strict access control, filename/path-traversal validation, and server-side MIME sniffing.
4. [x] Wire `internal/journal` routes into `internal/server/server.go`, update `internal/server/server_test.go` route discovery, and document all 6 routes and schemas in `api/openapi.json`.
5. [x] Add comprehensive backend integration tests in `internal/server/journal_test.go`, including strict tests that work notes and internal files never reach requesters or unauthorized users.
6. [x] Add multipart `upload` helper to `web/src/api/client.ts` and implement `web/src/records/journal.ts`, `JournalSection.vue`, `FilesSection.vue`, and `journal.test.ts`.
7. [x] Integrate `JournalSection` and `FilesSection` into `web/src/records/RecordDialog.vue` and `web/src/requests/RequestDetails.vue`.
8. [x] Add translated strings to all 5 locale files (`en`, `de`, `fr`, `he`, `pt-BR`) and verify with `npm run check:locales`.
9. [x] Add Playwright E2E tests in `web/e2e/journal.spec.ts` and update `docs/compat/decisions.md` and `docs/known-gaps.md`.
10. [x] Run full Go tests (`go vet`, `gofmt`, `go test -race ./...`), frontend checks (`typecheck`, `check:locales`, `check:licenses`, `npm test`, `npm run build`), and CI verification.
