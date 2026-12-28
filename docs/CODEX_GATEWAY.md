# Codex subscription gateway

The model calls of the agent go through `internal/codexgw`, a part of Tank's own process. It
adds the operator's ChatGPT sign-in to the request and sends it to the Codex backend. The agent
loop calls it directly, without HTTP and without a key.

The same gateway can also be offered over HTTP, for a tool beside Tank: `POST /v1/responses` on
port 8790, with `CODEX_GATEWAY_KEY` as Bearer key, compared in constant time before the request
body or the sign-in file is read. Without this key there is no listener. The port is not
published on the host.

`TANK_CODEX_AUTH_PATH` points to `/codex-auth/auth.json` in the writable volume `codex-auth`,
provided by the operator. Tank does not search the host's Codex configuration, start
`codex login`, fall back to an API key, or begin a sign-in. The session containers have no mount
of this volume. At start Tank only reads the file and checks its form; it sends nothing. Missing
or invalid credentials prevent the start. An access token that is still valid works without a
refresh token until a refresh is needed; then the answer is `codex_login_required`.

## Protocol evidence

Verified against official OpenAI documentation and public source; none of the
checks used real credentials or authenticated endpoints.

* [Sign in with ChatGPT through a gateway](https://learn.chatgpt.com/docs/enterprise/sign-in-with-chatgpt-through-a-gateway)
  documents `https://chatgpt.com/backend-api/codex`, the ChatGPT Bearer credential,
  `ChatGPT-Account-ID`, and separating the gateway credential from provider auth.
  Here the caller has no credential of the provider; Tank loads it and adds the OAuth headers.
* Public [openai/codex](https://github.com/openai/codex/tree/ce0323f2f2d3b25e82806cd555237da3db4e1897),
  pinned at `ce0323f2f2d3b25e82806cd555237da3db4e1897` for this inspection:
  [auth storage](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/login/src/auth/storage.rs)
  defines `tokens.access_token`, `refresh_token`, `id_token`, `account_id`,
  `last_refresh`, and `auth_mode`;
  [token data](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/login/src/token_data.rs)
  defines JWT expiry and the ID token account claim;
  [auth manager](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/login/src/auth/manager.rs)
  defines the fixed refresh URL `https://auth.openai.com/oauth/token`, public CLI
  client ID `app_EMoamEEZ73f0CkXaXp7hrann`, five-minute proactive window,
  eight-day fallback schedule, and saving optional rotated tokens;
  [OAuth client](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/login/src/oauth/client.rs)
  defines the JSON refresh grant (`grant_type`, `client_id`, `refresh_token`,
  `refresh_reason`, including `proactive_expiry` and `unauthorized_recovery`);
  [Responses endpoint](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/codex-api/src/endpoint/responses.rs)
  sends streaming `/responses` with SSE acceptance;
  [rate-limit headers](https://github.com/openai/codex/blob/ce0323f2f2d3b25e82806cd555237da3db4e1897/codex-rs/codex-api/src/rate_limits.rs)
  define the provider's usage/reset headers.
* The request is an ordinary Responses request. The Codex backend does not accept all of its
  fields, so Tank moves the first system and developer instructions from the input to the
  top-level `instructions`, sends `store: false` and `stream: true`, and removes
  `max_output_tokens`, `temperature`, `prompt_cache_retention` and `prompt_cache_options`.
  Tools, reasoning effort, encrypted reasoning, service tier, usage, function calls and
  everything else pass through. The gateway sets no spending, token or daily limit.

These sources establish protocol compatibility, not account entitlement to a model.
The provider omits Content-Type on its SSE responses, so nonstream collection
uses body framing while preserving actual JSON objects.

## External broker upstream

Setting both `TANK_CODEX_UPSTREAM_URL` (an `http`/`https` Responses URL, for
example a local Codex broker account route) and the secret
`TANK_CODEX_UPSTREAM_KEY` switches the gateway to an external upstream. In that
mode the gateway sends the translated request to that URL with
`Authorization: Bearer <TANK_CODEX_UPSTREAM_KEY>` only: it does not read the
OAuth file, never refreshes, and sends no `ChatGPT-Account-ID` header. The key is
registered for redaction and appears in no logs or responses. The URL alone
selects the mode: with a URL and a missing or malformed key the gateway refuses to
start (`codex_upstream_invalid`), and without a URL it keeps the fixed ChatGPT
OAuth destination described below. `tank doctor` checks that the key is set
(`codex_upstream_key`) in this mode and that the OAuth file exists
(`codex_auth_file_present`) otherwise.

## Refresh and isolation

Provider destinations are fixed module constants and cannot be changed by request
headers, body parameters or environment proxy settings. Redirects are never
followed. There is no cookie jar. Incoming cookies, authorization,
account, routing and arbitrary headers are never forwarded. The internal key
never leaves Tank.

Every model call reloads the auth file, observing an operator's replacement.
Refreshes run one at a time and recheck current credentials. A 401
triggers at most one refresh/retry; concurrent 401s reuse the replacement. A wave
of simultaneous failed refreshes shares the same failure for one second to avoid
replaying a rejected refresh token immediately. This is refresh-failure
coalescing, not a model usage limit. A request disconnect does not cancel an
in-flight refresh: it still stores the rotated tokens, and the shutdown waits for it.

The refresh response is validated before replacement. Optional absent refresh and
ID tokens retain their previous values. Tank reloads and merges the file before
writeback, preserving unrelated fields. If its token fields changed during the
exchange, the operator's replacement wins. Writes use an adjacent mode-0600 temp
file, file fsync, atomic replace, and directory fsync. The volume must have a
single active Tank gateway writer; atomic replacement protects partial reads,
but there is no distributed lock for multiple containers or an external writer
racing at the exact replacement instant.

The HTTP boundary returns static local errors and does not print provider
exceptions, credentials, request bodies or auth documents. Known internal keys,
access tokens, refresh tokens, ID tokens, old rotated credentials, and their JSON
and URL-escaped forms are redacted from provider response bodies and allowed
response header values. The streaming redactor retains incomplete secret prefixes
across arbitrary chunk boundaries. An explicit response-header allowlist excludes
cookies, authorization and arbitrary upstream headers.

## Streaming and usage limits

SSE bytes are forwarded as they arrive, at the speed of the reader.
Downstream disconnect cancels the upstream model stream; all paths close the
upstream response. Existing `response.failed`/`error` events pass through, including
usage-limit reset data. A broken upstream stream adds a static SSE error instead
of pretending it completed. Nonstream callers collect the terminal Responses
object, and a stream without a terminal response fails explicitly.

Provider HTTP status, error JSON, `Retry-After`, recognized `x-ratelimit-*` and
Codex primary/secondary usage/reset headers are retained. A provider 429 remains a
429; Tank invents no retry/reset time and does not automatically retry it. It
never converts usage limits into a local budget.

## Tests

```sh
go test ./internal/codexgw
```

The tests use temporary files with false tokens and false keys, and scripted servers instead of
the provider. They cover the check of the internal key before anything is read, the isolation of
headers and cookies, the translation of requests, provider errors and limits, expired tokens,
several failed calls at once with one refresh, an operator who replaces the file meanwhile,
invalid answers, file mode 0600, refused redirects, secrets split between two chunks, and
interrupted streams. Live calls, a live refresh and the entitlement of the account are not
tested.
