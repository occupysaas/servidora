# Quickstart

You need Docker or Podman with Compose. This runs Servidora on your own computer,
where nobody else can reach it.

## 1. Start it

```bash
git clone https://github.com/occupysaas/servidora.git
cd servidora
docker compose up -d --build
docker compose run --rm servidora add-user -email you@example.com -name "Your name" -admin
```

The last command asks for a password of at least 12 characters. Then open
<http://127.0.0.1:8080> and sign in.

To run a published version instead of building one, follow the instructions in its
[release notes](https://github.com/occupysaas/servidora/releases).

## 2. Report an incident

Choose **Portal** and report a problem, as anyone in your company would. Then
choose **Home** and **Incident** to see it as an agent does. Open it to assign it,
comment on it and resolve it.

## 3. Add an agent

Agents work on what others report. Add an account first:

```bash
docker compose run --rm servidora add-user -email agent@example.com -name "An agent"
```

Then choose **Home** and **Role of a person**, and create a record with that person and
the role `agent`. Everyone without a role only sees what they reported or asked for.

## 4. Connect a program

Programs sign in with an API token. This makes one and saves it in a file that only
you can read. It asks for your password.

```bash
site=http://127.0.0.1:8080
umask 077
read -rsp 'Password: ' password && echo
python3 - "$site" you@example.com 3<<<"$password" <<'PY' > servidora-token
import http.cookiejar, json, os, sys, urllib.request
site, email = sys.argv[1:]
web = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()))
def post(path, body):
    request = urllib.request.Request(site + "/api/servidora/1/" + path, json.dumps(body).encode(), {"Content-Type": "application/json"})
    return json.load(web.open(request))
post("session", {"email": email, "password": os.fdopen(3).read().rstrip("\n")})
print(post("tokens", {"name": "Quickstart"})["token"])
PY
unset password
```

Use it with the Table API:

```bash
curl -H "Authorization: Bearer $(cat servidora-token)" \
  "$site/api/now/table/incident?sysparm_limit=5&sysparm_fields=number,short_description"
```

Clients that want a user name and password take your email address and the token.
[The Table API](compat/table-api.md) and [the other APIs](compat/more-apis.md) say
what works.

## 5. Go further

- `docker compose run --rm servidora help` lists the settings for email, single
  sign-on, your own address and more. Put them in a file called `.env`.
- To let others use it, put a proxy with HTTPS in front, and set `SERVIDORA_URL` and
  `SERVIDORA_PROXIES`.
- [Upgrades and backups](../README.md#upgrade)
- [What doesn't work yet](known-gaps.md)

To delete it with all its data, run `docker compose down --volumes`.
