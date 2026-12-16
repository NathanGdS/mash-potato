# Mash Potato test DSL

Each item of a request's `tests` array is ONE assertion. Only these five forms exist. Write them
exactly as shown: lower-case keywords, one space around `==` / `contains` / `exists`, no trailing
punctuation. Any other line is dropped by the app during sync (reported in `warnings`).

| # | Form | Passes when |
|---|---|---|
| 1 | `status == <int>` | The HTTP status code equals the integer. |
| 2 | `header["<Name>"] == <value>` | The first value of that response header equals `<value>` exactly. |
| 3 | `header["<Name>"] contains <substring>` | The first value of that header contains `<substring>` (case-sensitive). |
| 4 | `body.<path> exists` | The JSON response body has a value at `<path>` (a `null` value counts as existing). |
| 5 | `body.<path> == <value>` | The value at `<path>`, formatted as text, equals `<value>`. |

## Rules

- **status**: a plain integer, e.g. `status == 201`. No ranges, no `2xx`, no lists.
- **header name**: write it in canonical form, because lookup is exact: each word capitalized,
  rest lower-case - `Content-Type`, `Cache-Control`, `X-Request-Id`, `X-Api-Key` (not `x-api-key`,
  not `X-API-Key`). Use double quotes inside the brackets and no spaces: `header["Content-Type"]`.
- **values**: written without quotes (`== application/json`). Surrounding `"` or `'` are stripped,
  so quoting is allowed but unnecessary. Values may contain spaces in `body ... ==` and header forms.
- **body path**: dot-separated object keys after `body.`: `body.id`, `body.data.user.email`.
  Only object keys. Keys must not contain dots or spaces.
- **body `==` formatting**: strings compare as their raw text (`body.status == active`), booleans as
  `true` / `false`, `null` as `<nil>`. Numbers are JSON floats: `42`, `3.5` work, but numbers
  >= 1000000 render in exponent form (`1e+06`) - use `exists` for those, and for any value that
  varies between runs (ids, timestamps, tokens).
- The response body must be a JSON object for `body.` assertions. If an endpoint returns a top-level
  array or non-JSON text, use `status` and header assertions only.

## NOT supported (never write these)

- `!=`, `<`, `>`, `<=`, `>=`, `===`, `in`, `matches`, regex, `not`, `and` / `or`.
- `contains` on `body` (`body.name contains Jo`) or `exists` on headers.
- Array indexes or wildcards: `body.items[0].id`, `body.items.0.id`, `body[*]`, `body.length`,
  `body.items.length`.
- Bare `body exists`, `body == ...`, `response.*`, `res.*`, `json.*`, `jsonData.*`.
- Status helpers: `status == 2xx`, `status ok`, `status is 200`, `status: 200`, `status==200`.
- Timing or size: `responseTime < 500`, `time < 1s`, `size > 0`.
- Type checks: `body.id is number`, `typeof`, schema validation.
- JavaScript / Postman / Chai syntax: `pm.test(...)`, `pm.response.to.have.status(200)`, `expect(...)`.
- Comments or multiple assertions on one line.

## What to generate per request

1. Always: `status == <documented success code>` (`200` GET/PUT/PATCH, `201` create, `204` delete
   when that is what the code returns - read the handler, do not assume).
2. For JSON object responses: 2-4 `body.<field> exists` for fields the code/schema guarantees
   (`id`, required DTO fields, pagination fields like `body.items` / `body.total`).
3. Optionally `body.<field> == <value>` only for constants (e.g. `body.status == ok` on a health route).
4. Optionally `header["Content-Type"] contains application/json` for JSON endpoints.
5. For `204` or `HEAD` responses: only the status assertion.

## Examples

Valid:

```
status == 200
status == 204
header["Content-Type"] == application/json; charset=utf-8
header["Content-Type"] contains application/json
header["X-Request-Id"] contains -
body.id exists
body.data.user.email exists
body.status == ok
body.active == true
body.role == "admin"
body.message == Not Found
```

Invalid format (dropped at sync, reported in `warnings`):

```
status != 500                         -> no != operator
status==200                           -> spaces are required
header['X-Request-Id'] exists         -> no exists on headers
body.name contains Jane               -> contains is header-only
body exists                           -> a path is required
pm.response.to.have.status(200)       -> not JavaScript
```

Accepted but ALWAYS fail (worse: they look fine and are kept, then fail on every run):

```
header["content-type"] == text/html   -> header name must be canonical (Content-Type)
body.items[0].id exists               -> no array indexes
body.items.length == 3                -> no length
status == 2xx                         -> status must be an exact integer
body.count == 1000000                 -> renders as 1e+06; use exists
```

Note: `header['Name']` with single quotes inside the brackets happens to parse, but always use double
quotes. In JSON payloads escape them: `"header[\"Content-Type\"] contains application/json"`.
