# OpenAI setup for Sofra

This guide describes the current application configuration. See the
[README](../README.md) for workflows, architecture and limitations.

## Configuration

From the project root, copy `.env.example` to `.env` only if you do not already
have a local `.env`. Fill in `OPENAI_API_KEY`. The configured default model is
`gpt-6-luna`; `OPENAI_MODEL` overrides it. Keep the key out of source and commits.

Run the same command in PowerShell or Bash:

```sh
go run ./cmd/sofra -llm -chat -user u_ok
```

Sofra and `openai-check` automatically read `.env` from the current working
directory. Existing environment variables take precedence, even if explicitly
empty. The file is optional when variables are supplied directly. Malformed or
unreadable files produce an error without exposing their contents. A missing key
fails before an API request. The offline cart command,
`go run ./cmd/sofra`, needs no key.

The current client uses the Responses endpoint, function calling and structured
JSON outputs. A replacement model must support the request features and low/medium
reasoning settings used by the code. The default is configured in
`internal/config/openai.go`. Availability depends on the API account; no fixed
pricing estimate is assumed.

## Request costs and boundaries

Requests are paid; no monetary estimate or account-wide cap is implemented.
The client sets `store: false` and does not automatically retry. That flag is not
a claim of zero service-wide retention. Inputs use the synthetic fixture data;
normal account/order read results are rendered by Go without a completion call.

| Flow | Typical model requests |
|---|---|
| Account, menu, order list, empty cart, tip history | 1 |
| Populated cart | 3: cart, menu and quote calls |
| Restaurant search with delivery candidates | 2: route and semantic matching |
| No delivery candidates | 1 |
| Knowledge answer | 1 routing request, plus 1 if evidence is available |
| Existing-cart order proposal | 1: `place_order` tool call; Go returns the proposal |
| Named order proposal | 2: route and `place_order` selection call |
| Cancellation proposal | 2: route and `cancel_order` selection call |
| Tip proposal | 2: route and `add_tip` selection call |
| Exact confirmation or replace/supplement command | 0 |
| Supported pending-order edit beginning with `confirm` | 1 `place_order` selection call |

Routing includes current cart IDs and quantities, adding a small amount of
input data without another request. Go does not attach pending confirmation codes
or private idempotency keys as model context. A code supplied in the user's text
cannot authorize a proposal call. Malformed or unsupported requests can stop
earlier. These are workflow counts,
not latency or billing guarantees. Natural-language matching remains fallible.

## Optional diagnostics

```sh
go run ./cmd/openai-check
```

This paid smoke check makes one request offering only `get_cart`, checks the
selected tool arguments, and executes no tool. It does not prove full application
behavior. For actual use, run the chat command above or:

```sh
go run ./cmd/sofra -llm -question "Where does my refund money go and when?"
```

Follow the focused-testing policy in [AGENTS.md](../AGENTS.md); do not run all live
suites after every edit.
