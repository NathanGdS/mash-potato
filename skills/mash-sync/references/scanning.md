# Scanning an API codebase

Goal: every HTTP endpoint the project serves, with method, full path, params, body, auth, group and
success response. Read the code; do not invent endpoints. Skip `node_modules`, `vendor`, `dist`,
`build`, `target`, `bin`, `obj`, `.venv`, `venv`, `__pycache__`, `.git`, generated clients and test
fixtures.

## 0. Prefer an OpenAPI / Swagger spec if one exists

Search for `openapi.{json,yaml,yml}`, `swagger.{json,yaml,yml}`, `*.openapi.*`, `api-docs*`, `docs/api*`.
If a spec is present and looks current (its paths match a sample of routes in the code), use it as the
primary source: `paths` -> requests, `tags` -> folders, `requestBody` examples/schemas -> bodies,
`responses` -> tests, `securitySchemes` -> auth, `servers[0].url` -> `baseUrl`. Then scan the code
only for routes missing from the spec.

## 1. Detect the framework

Check dependency manifests first (`package.json`, `go.mod`, `requirements*.txt`, `pyproject.toml`,
`Pipfile`, `pom.xml`, `build.gradle*`, `Gemfile`, `composer.json`, `*.csproj`), then search code.
A repo can hold several services (monorepo): ask the user which one(s) to sync if it is unclear.

| Stack | Where routes live / what to search |
|---|---|
| Express | `app.get/post/put/patch/delete(`, `router.<method>(`, `app.use('/prefix', router)` (prefixes compose across files), `express.Router()`. |
| Fastify | `fastify.<method>(`, `fastify.route({ method, url, schema })`, `register(plugin, { prefix })`; `schema.body` / `schema.response` give bodies and tests. |
| Koa | `@koa/router` / `koa-router`: `router.<method>(`, `new Router({ prefix })`, nested `router.use('/x', sub.routes())`. |
| Hono | `app.<method>(`, `app.route('/prefix', sub)`, `new Hono().basePath('/api')`, `zValidator('json', schema)` for bodies. |
| NestJS | `@Controller('prefix')` + `@Get/@Post/@Put/@Patch/@Delete(':id')`; `app.setGlobalPrefix('api')` and versioning in `main.ts`; DTO classes (`@Body() dto: CreateXDto`) with `class-validator` decorators for bodies; `@Query()`, `@Param()`; `@UseGuards(AuthGuard...)` / `@ApiBearerAuth()` for auth; `@HttpCode(...)` for status. |
| Next.js | App Router: `app/**/route.{ts,js}` exporting `GET`/`POST`/...; path = folder path, `[id]` -> `{{id}}`, `[...slug]` -> `{{slug}}`, `(group)` folders are not in the URL. Pages Router: `pages/api/**` default handler, check `req.method` branches. |
| FastAPI | `@app.<method>("/path")`, `APIRouter(prefix=..., tags=[...])`, `app.include_router(r, prefix=...)`; Pydantic models for bodies; `status_code=` for tests; `Depends(oauth2_scheme)` / `HTTPBearer` for auth; `/{id}` -> `{{id}}`. |
| Flask | `@app.route("/path", methods=[...])` (default GET), `@bp.<method>`, `Blueprint(url_prefix=...)`, `register_blueprint(bp, url_prefix=...)`; `<int:id>` -> `{{id}}`. |
| Django REST | `urls.py` `path()`/`re_path()` + `include()` prefixes; `DefaultRouter().register('users', UserViewSet)` -> list/create on `users/`, retrieve/update/partial_update/destroy on `users/{{id}}/` (keep the trailing slash), plus `@action` routes; serializers for bodies; `permission_classes` / `DEFAULT_AUTHENTICATION_CLASSES` for auth. |
| Spring | `@RestController` + `@RequestMapping("/prefix")` on the class + `@GetMapping/@PostMapping/...` on methods; `@PathVariable`, `@RequestParam(required=...)`, `@RequestBody Dto`; `server.servlet.context-path` and `server.port` in `application.{properties,yml}`; `@ResponseStatus(HttpStatus.CREATED)`; Spring Security config for auth. |
| Go net/http | `http.HandleFunc("/path"`, `mux.Handle(`, Go 1.22 patterns `"GET /users/{id}"`; check `r.Method` switches. |
| Go chi | `r.Get/Post/...(`, `r.Route("/prefix", func(r chi.Router)`, `r.Mount(`, `r.Group(` + `r.Use(authMiddleware)`; `{id}` -> `{{id}}`. |
| Go gin | `r.GET/POST/...(`, `g := r.Group("/api")`, `g.Use(...)`; `:id` / `*path`; `ShouldBindJSON(&dto)` with `binding:"required"` tags for bodies; `c.JSON(http.StatusCreated, ...)` for status. |
| Go echo | `e.GET/POST/...(`, `e.Group("/api", mw)`, `c.Bind(&dto)`. |
| Go fiber | `app.Get/Post/...(`, `app.Group("/api")`, `c.BodyParser(&dto)`. |
| Rails | `config/routes.rb`: `resources :users` -> index/create/show/update(PATCH and PUT: use PATCH)/destroy; `namespace :api do`, `scope`, `member`/`collection` blocks; strong params (`params.require(:user).permit(...)`) for bodies; run `bin/rails routes` only if the user allows running the app's tooling. |
| Laravel | `routes/api.php` (implicit `/api` prefix) and `routes/web.php`; `Route::get/post/...`, `Route::apiResource('users', ...)`, `Route::prefix()->group()`, `->middleware('auth:sanctum')`; FormRequest `rules()` for bodies; `{id}` / `{id?}` -> `{{id}}`. |
| ASP.NET Core | `[ApiController]` + `[Route("api/[controller]")]` (`[controller]` = class name minus `Controller`) + `[HttpGet("{id}")]`; minimal APIs `app.MapGet/MapPost(`, `MapGroup("/api")`; `[FromBody]`, `[FromQuery]`; `[Authorize]` / `.RequireAuthorization()`; port in `Properties/launchSettings.json` (`applicationUrl`). |

Other stacks (Hapi, AdonisJS, Express-style frameworks, Ktor, Micronaut, Quarkus, Phoenix, Actix,
Axum, Rocket, Sinatra...): apply the same approach: find the route registration calls, then resolve
prefixes, params and bodies.

## 2. Resolve each endpoint

- **Full path**: concatenate every prefix (global prefix, versioning like `/v1`, mounted routers,
  controller prefix, method path). Normalize double slashes. Keep trailing slashes the framework
  requires (Django).
- **Path params**: `:id`, `{id}`, `<id>`, `<int:id>`, `[id]`, `{id:int}` -> `{{id}}`. Use one variable
  per distinct name and add it to the environment variables with a realistic sample (`1`, a UUID
  if the type is UUID, a slug...). Rename generic duplicates for clarity only when the same route
  has two `id`s (`{{userId}}`, `{{postId}}`).
- **Query params**: put them in `params`, not in the URL. Required -> `enabled: true` with a sample
  value; optional -> `enabled: false`. Pagination defaults (`page=1`, `limit=20`) enabled.
- **Body**: derive from the DTO/schema/validator; include every required field and the important
  optional ones with realistic values (`"jane@example.com"`, `"2025-01-31"`, `32.9`) that satisfy the
  validation rules. JSON APIs -> `bodyType: "json"`; form posts -> `urlencoded`; multipart ->
  `form-data` (text fields only; tell the user about file fields). GET/HEAD/DELETE: no body unless the
  code reads one.
- **Success status**: from the code (`status(201)`, `@HttpCode`, `status_code=`, `StatusCreated`,
  `CreatedAtAction`), else framework default (usually 200; Nest POST defaults to 201).
- **Response fields**: from response DTOs/schemas/serializers or the object literal returned; use
  only fields that are guaranteed, for `body.<field> exists` tests.

## 3. Base URL

`baseUrl` = scheme + host + port (+ a global prefix shared by ALL routes, if any). Look in order:
OpenAPI `servers`, `.env.example` / `.env.sample` / `.env.template` (`PORT`, `APP_URL`), config files
(`application.yml` `server.port`, `launchSettings.json`, `config/*.{js,ts,json,yml}`), the listen
call (`app.listen(3000)`, `uvicorn.run(port=...)`, `r.Run(":8080")`), `Dockerfile` `EXPOSE`,
`docker-compose.yml` host port mapping, `package.json` scripts (`--port`). Fallback defaults:
Express/Koa/Hono/Nest/Next `http://localhost:3000`, Fastify `3000`, FastAPI/uvicorn `8000`, Django
`8000`, Flask `5000`, Spring `8080`, Go (no explicit port) `8080`, Rails `3000`, Laravel `8000`,
ASP.NET Core `5000` (or `launchSettings.json`). Tell the user which source you used.

Reading `.env`: you may look at variable NAMES and non-secret values such as `PORT` or `HOST`.
Never copy secrets (keys, tokens, passwords, connection strings) into the payload.

## 4. Folders (grouping)

Use the first that applies, consistently across the whole collection:

1. OpenAPI tags / FastAPI `tags=` / Nest `@ApiTags` / Spring controller.
2. Controller, router or route file (`users.controller.ts` -> `users`, `routes/orders.js` -> `orders`).
3. First meaningful path segment after common prefixes (`/api/v1/users/{id}` -> `users`).

Names are lower-case resource names (`users`, `orders`, `auth`). Nest sub-resources as subfolders only
when the codebase itself nests them (e.g. `admin/users`). Authentication endpoints (`/login`,
`/logout`, `/register`, `/token`, `/auth/*`) go into an `auth` folder. Other endpoints with no group
(`/health`, `/`, a path segment used by a single endpoint) go into root-level `requests`.

Order inside each folder, so the collection reads top-down and runs in a sensible order:
List, Create, Get, Update/Replace, other actions, Delete. Ties keep the code's order.

Endpoints that are deliberately slow (sleeps, exports, reports, long queries) get `timeoutSeconds`
of about twice their expected duration, minimum 30.

## 5. Request names

`"<Verb> <resource>"`, unique within the folder, sentence case:

| Endpoint | Name |
|---|---|
| `GET /users` | `List users` |
| `GET /users/{id}` | `Get user` |
| `POST /users` | `Create user` |
| `PUT /users/{id}` | `Replace user` (or `Update user` if it is the only update) |
| `PATCH /users/{id}` | `Update user` |
| `DELETE /users/{id}` | `Delete user` |
| `POST /users/{id}/activate` | `Activate user` |
| `GET /users/{id}/orders` | `List user orders` |
| `POST /auth/login` | `Login` |

If the handler has a clear name or summary (OpenAPI `summary`, method name `resetPassword`), use it:
`Reset password`.

## 6. Auth mapping

Use the auth fields, not an `Authorization` header. Map the detected scheme to `authType` /
`authConfig` and reference environment variables (secret ones with value `CHANGE_ME`,
`"secret": true`); never put a literal credential anywhere in the payload:

| Code shows | `authType` | `authConfig` | Env variables |
|---|---|---|---|
| `Authorization: Bearer`, JWT, OAuth2 bearer, `HTTPBearer`, `auth:sanctum`, `[Authorize]` with JWT | `bearer` | `{"token":"{{token}}"}` | `token` (secret) |
| HTTP Basic | `basic` | `{"username":"{{username}}","password":"{{password}}"}` | `username`, `password` (secret) |
| API key header (`X-API-Key`...) | `apikey` | `{"keyName":"X-API-Key","keyValue":"{{apiKey}}","addTo":"header"}` | `apiKey` (secret) |
| API key query param (`?api_key=`) | `apikey` | `{"keyName":"api_key","keyValue":"{{apiKey}}","addTo":"query"}` | `apiKey` (secret) |
| Session cookie / CSRF / custom scheme | `none` | `{}` | Add a header (e.g. `Cookie: {{sessionCookie}}`) and mention it to the user. |
| Public route | `none` | `{}` | - |

Apply auth per request: only routes behind the guard/middleware get it; login/register/health stay
`none`. Use the exact header name the code reads for `keyName`.
