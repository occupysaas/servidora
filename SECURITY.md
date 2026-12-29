# Security policy

Servidora is a service desk. It will hold a company's tickets, requests, files
and email, so we take vulnerability reports seriously and are grateful for them.

## Reporting a vulnerability

**Please do not open a public issue, discussion or pull request for a security
problem.**

Email **security@occupysaas.com**, or use GitHub's
[private vulnerability reporting](https://github.com/occupysaas/servidora/security/advisories/new)
on this repository.

Please include:

- the version or commit, and relevant configuration with secrets removed;
- the steps to reproduce, and what an attacker gains;
- whether you believe it is being exploited.

Never include:

- passwords, tokens or keys that work;
- real people's data, or files exported from a real system;
- the address or account details of a live site.

If a credential has leaked, revoke it first. If you would like to send a fix,
attach it to the private report rather than opening a public pull request.

## Supported versions

Security fixes land on `main` and come with the next release.

| Version | Security fixes |
|---|---|
| The latest stable release | Yes |
| The latest preview, such as `0.1.0-rc.1`, until its stable release | Yes, in the next preview |
| Earlier releases and previews, and old commits | No |

## What to expect

- We aim to acknowledge your report within 3 working days.
- We aim to send an initial assessment (confirmed or not, and a severity) within
  10 working days.
- We aim to fix critical and high-severity issues within 30 days of
  confirmation, and keep you informed until then.
- We publish a GitHub security advisory with the fix and credit you, unless you
  prefer otherwise. Please keep the issue confidential until then.

This is a volunteer-maintained project before its first stable release, so these are
targets, not contractual guarantees.

## Scope

In scope:

- the server: its APIs, sign-in, roles and access rules, imports, file handling,
  and email in and out;
- the web app and the self-service portal;
- database migrations;
- release files and the pipeline that builds them, once releases exist.

Out of scope:

- vulnerabilities in third-party dependencies that Servidora does not expose
  (report them upstream; tell us if Servidora is affected);
- issues that need a malicious operator, or someone who already has direct
  access to the database;
- features that the [roadmap](docs/paths/README.md) lists but that aren't built;
- denial of service by sheer traffic volume. Single requests that cost far more
  to process than to send are in scope.

Servidora is planned to share code with its sibling projects, such as
[SalesCompel](https://github.com/occupysaas/salescompel) and
[Gidora](https://github.com/occupysaas/gidora). If you know that a problem
affects one of them too, say so in the same report.

Behavior that differs from ServiceNow's documentation but is not a security
problem is a normal bug: please open a public issue.

Never test against ServiceNow's services to find or confirm a problem in
Servidora. See [CLEAN_ROOM.md](CLEAN_ROOM.md).
