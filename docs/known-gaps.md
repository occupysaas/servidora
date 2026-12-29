# Known gaps

What doesn't work yet and isn't an item on the [roadmap](paths/README.md) by itself.

| Since | Gap | Until then |
|---|---|---|
| F4 | People can't change or reset their own password. | Whoever runs the server uses `servidora set-password`. |
| F4 | There are no pages for accounts or API tokens. | `servidora add-user`, and the API for tokens. |
| F4 | One sign-in provider, without groups from it. Someone needs an account before their first single sign-on. | `servidora add-user -no-password` |
| F4 | Nothing sends email yet except `servidora test-email`. | |
| F4 | Pull requests aren't checked against GitHub's list of vulnerable packages. That needs a public repository. | `security.yml` checks each week and when packages change on `main`. |
