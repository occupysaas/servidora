# F4: Server and app skeleton

Status: built (2026-12-28). The maintainer asked for the work to go ahead without
separate approvals of the spec and the plan, so this page is both.

## Goal

Start Servidora, sign in and see an empty app, on a foundation that later items build on.

## Approaches

- **Fork all of Gidora and delete the issue tracker.** Quick to start, but its hundred
  migrations and its Jira error format would stay for good.
- **Copy the foundation's packages and trim them (chosen).** One fresh migration, and only
  code that something uses.
- **Write it new.** Sign-in and its limits have been reviewed and tested in Gidora. New code
  would lose that.

## Design

Everything comes from Gidora at commit `8fbdf5e2f5da44d9308af10e8fd3e19bff8441af`.

| Part | Kept | Left out |
|---|---|---|
| `internal/store` | Migrations in one transaction, a database for each test | Gidora's migrations |
| `internal/auth` | Passwords, sessions, API tokens, limits on wrong passwords, one OpenID Connect provider, signing out there too | Groups, SCIM, several providers, OAuth programs, password links |
| `internal/mail` | SMTP with a password or OAuth, translated messages | Summaries, unsubscribing |
| `internal/server` | Health check, web app, security headers, slow requests end | Every product route |
| `web/` | Theme, font, dialogs, menus, forms, sign-in | Every product page |
| CI | Go, web, browser and image jobs, sign-off, weekly security check | Picking jobs by what changed, until the jobs are slow |

Choices:

- **App shell: Gidora's.** It has the colours and the dialogs that
  [the UI guidelines](../../agents.md#uiux-guidelines) ask for: only the X, Escape and a
  dialog's own buttons close it.
- **Servidora's own API is under `/api/servidora/1`,** described in `api/openapi.json`. A
  test compares it with the server's routes. `/api/now` stays free for T3.
- **People's ids have the form of record ids,** 32 hexadecimal digits, so that T-items can
  make people records in a table.
- **The first single sign-on links an account by its verified email address.** With one
  provider, whoever runs the server chose to trust it.
- **Five languages:** English, German, French, Brazilian Portuguese and Hebrew. Hebrew keeps
  right-to-left pages honest.

## Checks

- Server tests: sessions end when they should, tokens can't make tokens, other sites can't
  act for someone, limits don't lock out the real person, and 17 kinds of forged or broken
  provider answers are refused.
- Browser tests on a desktop and a phone, light and dark, in English, German and Hebrew:
  signing in and out, accessibility, alignment, and nothing wider than the window.
- The image is built, started with `compose.yaml`, signed in to and restarted.
