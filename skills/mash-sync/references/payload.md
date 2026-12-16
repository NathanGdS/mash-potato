# mash-sync v1 payload and result

Endpoint: `POST /v1/sync` with `Authorization: Bearer <token>` and `Content-Type: application/json`.
Max body: 10 MiB. Errors are `{"error":"<message>"}` (400 adds `"details":[...]`).

## Other endpoints

| Call | Response |
|---|---|
| `GET /v1/health` | `{"app":"mash-potato","apiVersion":1}` |
| `GET /v1/environments` | `{"activeEnvironmentId":"<id or empty>","environments":[{"id":"...","name":"...","isGlobal":true,"variables":[{"key":"baseUrl","isSecret":false}]}]}` - variable values are never returned |
| `POST /v1/environments` body `{"name":"Local"}` | 201 `{"id":"...","name":"Local","isGlobal":false}`; 409 if the name exists (case-insensitive) |
| `GET /v1/collections` | `{"collections":[{"id":"...","name":"..."}]}` |

You normally do not need `POST /v1/environments`: `environment.create: true` in the sync payload
creates the environment in the same call.

## Payload

| Field | Type | Notes |
|---|---|---|
| `dryRun` | bool | `true` = validate and report, ZERO writes. Always dry-run first. |
| `collection` | string | Required, non-empty. Collection name (exact, case-sensitive match for conflicts). |
| `resolution` | string | `""` \| `"merge"` \| `"replace"` \| `"copy"`. See Resolutions. |
| `environment` | object | Optional. Omit to touch no environment. |
| `environment.id` | string | Target by id ... |
| `environment.name` | string | ... or by name (case-insensitive match). |
| `environment.create` | bool | Create the environment by `name` if missing. If `false` and missing: error. |
| `environment.setActive` | bool | Make it the active environment. Use `false` for Global. |
| `environment.variables` | array | `{"key","value","secret"}`. Only keys that do NOT exist yet are set; existing keys are never overwritten (reported in `variablesSkipped`). `secret: true` stores the value encrypted. |
| `folders` | array | `{"name","folders":[...],"requests":[...]}`; `folders` nests with the same shape. |
| `requests` | array | Root-level request items (not in any folder). |

### Request item

| Field | Type | Default | Allowed values / notes |
|---|---|---|---|
| `name` | string | - | Required, non-empty. `"<Verb> <resource>"`, e.g. `"List users"`. |
| `method` | string | - | `GET` `POST` `PUT` `PATCH` `DELETE` `HEAD` `OPTIONS` (case-insensitive, stored upper-case). |
| `url` | string | - | Start with `{{baseUrl}}`; path params as `{{var}}`. No query string here: use `params`. |
| `headers` | array | `[]` | `{"key","value","enabled"}`. Do not add `Content-Type` for `json`/`urlencoded`/`form-data`; the app sets it. Do not add `Authorization` here; use auth fields. |
| `params` | array | `[]` | Query params, `{"key","value","enabled"}`. Optional params: `"enabled": false`. |
| `bodyType` | string | `"none"` | `none` \| `json` \| `raw` \| `form-data` \| `urlencoded` |
| `body` | string | `""` | `json`/`raw`: the body text as a JSON **string** (escape it). `form-data`/`urlencoded`: a JSON-encoded string of a `{"key","value","enabled"}` array. `none`: `""`. |
| `authType` | string | `"none"` | `none` \| `bearer` \| `basic` \| `apikey` |
| `authConfig` | object | `{}` | `bearer`: `{"token":"{{token}}"}`; `basic`: `{"username":"{{username}}","password":"{{password}}"}`; `apikey`: `{"keyName":"X-API-Key","keyValue":"{{apiKey}}","addTo":"header"}` (`addTo`: `"header"` \| `"query"`). |
| `timeoutSeconds` | int | `30` | |
| `tests` | string array | `[]` | One assertion per item, see `tests-dsl.md`. Invalid lines are dropped with a warning (not fatal). |
| `preScript` | string | `""` | Not supported: omit it. Any non-empty value is a validation error. |
| `postScript` | string | `""` | Not supported: omit it. Any non-empty value is a validation error. |

Validation (HTTP 400 with `details`, nothing written): empty `collection`; empty folder/request
`name`; unknown `method`, `bodyType` or `authType`; a non-empty `preScript`/`postScript`. Targeting an environment that does not exist with
`create: false` is also an error: use `create: true` unless the user wants an existing environment only.

## Resolutions

Only matter when a collection named `collection` already exists.

- `""` - dry run reports `"conflict": true` and the existing id; a real run returns HTTP 409.
- `merge` (default choice) - reuse the existing collection; create missing folders by path; match
  requests by (METHOD, URL) anywhere in the collection and update them (they stay in their current
  folder); otherwise create. An update replaces the name, headers, params, body, auth, timeout and
  tests with the payload's; the request's scripts are kept. Nothing is deleted. If a merge fails
  midway (HTTP 500), the requests written before the failure stay updated: it is not rolled back.
- `replace` - create the collection fresh, then delete the existing one (with all its requests and
  folders) once everything else succeeded.
- `copy` - create `"<name> (copy)"` (then `" (copy 2)"`, ... if taken).

## Result (HTTP 200)

```json
{"dryRun":true,
 "collection":{"id":"","name":"my-api","exists":false},
 "conflict":false,
 "resolution":"",
 "counts":{"folders":3,"requests":12,"tests":30,"created":12,"updated":0,"deleted":0},
 "environment":{"id":"","name":"Local","exists":false,"created":true,"variablesSet":["baseUrl"],"variablesSkipped":[]},
 "warnings":[]}
```

- `collection.exists` / `collection.id` - set when a collection with that name exists.
- `counts.tests` - valid tests that will be (or were) stored, after dropping invalid lines.
- `counts.created` / `updated` / `deleted` - requests. `updated` only with `merge`; `deleted` only
  with `replace`.
- `environment.created` - the environment was (or will be) created by this sync.
- `warnings` - e.g. `"users/Get user: dropped invalid test: body.items[0] exists"`
  (`<folder path>/<request>: dropped invalid test: <line>`).

HTTP 409 (real run, conflict): `{"error":"...","conflict":true,"existing":{"id":"...","name":"..."}}`.

## Complete example

Project `shop-api` (Express on port 3000, JWT bearer auth):

```json
{
  "dryRun": true,
  "collection": "shop-api",
  "resolution": "",
  "environment": {
    "name": "Local",
    "create": true,
    "setActive": true,
    "variables": [
      {"key": "baseUrl", "value": "http://localhost:3000", "secret": false},
      {"key": "token", "value": "CHANGE_ME", "secret": true},
      {"key": "productId", "value": "1", "secret": false}
    ]
  },
  "folders": [
    {
      "name": "auth",
      "folders": [],
      "requests": [
        {
          "name": "Login",
          "method": "POST",
          "url": "{{baseUrl}}/auth/login",
          "bodyType": "json",
          "body": "{\n  \"email\": \"jane@example.com\",\n  \"password\": \"s3cret-Passw0rd\"\n}",
          "tests": ["status == 200", "body.token exists"]
        }
      ]
    },
    {
      "name": "products",
      "folders": [],
      "requests": [
        {
          "name": "List products",
          "method": "GET",
          "url": "{{baseUrl}}/products",
          "params": [
            {"key": "page", "value": "1", "enabled": true},
            {"key": "category", "value": "books", "enabled": false}
          ],
          "authType": "bearer",
          "authConfig": {"token": "{{token}}"},
          "tests": ["status == 200", "body.items exists", "body.total exists"]
        },
        {
          "name": "Get product",
          "method": "GET",
          "url": "{{baseUrl}}/products/{{productId}}",
          "authType": "bearer",
          "authConfig": {"token": "{{token}}"},
          "tests": ["status == 200", "body.id exists", "body.price exists"]
        },
        {
          "name": "Create product",
          "method": "POST",
          "url": "{{baseUrl}}/products",
          "headers": [{"key": "Accept", "value": "application/json", "enabled": true}],
          "bodyType": "json",
          "body": "{\n  \"name\": \"Clean Code\",\n  \"price\": 32.9,\n  \"category\": \"books\"\n}",
          "authType": "bearer",
          "authConfig": {"token": "{{token}}"},
          "timeoutSeconds": 30,
          "tests": ["status == 201", "body.id exists", "header[\"Content-Type\"] contains application/json"]
        },
        {
          "name": "Upload product image",
          "method": "POST",
          "url": "{{baseUrl}}/products/{{productId}}/image",
          "bodyType": "form-data",
          "body": "[{\"key\":\"alt\",\"value\":\"Front cover\",\"enabled\":true}]",
          "authType": "bearer",
          "authConfig": {"token": "{{token}}"},
          "tests": ["status == 200"]
        }
      ]
    }
  ],
  "requests": [
    {
      "name": "Health check",
      "method": "GET",
      "url": "{{baseUrl}}/health",
      "tests": ["status == 200", "body.status == ok"]
    }
  ]
}
```

Note: `form-data` bodies carry text fields only; file parts are not supported, so add the text
fields and mention the file field to the user.
