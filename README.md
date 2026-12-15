# Sofra

A Go CLI assistant for food delivery. It uses
OpenAI for intent and semantic interpretation, trusted Go code for data access and
transactions, and schema-validated JSON for every assistant response.

The application supports account/cart reads, restaurant search, menus, order
history, KB answers, and confirmed mock orders, cancellations and tips. State is
shared within a chat and resets when the process exits. No real payment is made.
All six required read tools and all three sensitive tool names are exposed in
their relevant model workflows. Sensitive calls prepare proposals; Go executes
only after separate confirmation.

## Quick start

Requires Go 1.22 or newer. Run commands from the repository root; the first build
may download the dependencies pinned in `go.mod` and `go.sum`.

Offline cart demo, without an API key:

```sh
go run ./cmd/sofra
```

For the LLM, copy `.env.example` to `.env` **only if `.env` does not exist**, fill
in your key, then run this in PowerShell, Bash, or your terminal:

```sh
go run ./cmd/sofra -llm -chat -user u_ok
```

Sofra automatically reads `.env` from the current working directory for OpenAI
configuration. Existing environment variables take precedence, including explicitly
empty values. A missing `.env` is allowed; malformed or unreadable files report an
error without printing their contents. No terminal loading script is needed.
`.env` is ignored by Git. Never put a real key in source, sample outputs or commits.
The configured default model is `gpt-6-luna`; `OPENAI_MODEL` overrides it.
API calls are paid. See [OpenAI setup](docs/openai.md) for configuration and request
counts. Once configured, the last command is the single-command interactive run.

Ask one question per line; enter `quit` to exit. Each answer is a complete JSON
object, not an element of one enclosing JSON array. Errors are also reported to
stderr where appropriate; command-line/configuration errors are operational output.

## Demo walkthrough

Start a shared session with the command above and try:

```text
what is in my cart
Is there a pizza place near me?
Show me the Burger Stop menu
How much is the delivery fee currently?
Order 2 cheeseburgers from Burger Stop
replace
```

The fixture cart contains 150 TL of Burger Stop items. Sofra asks whether the
requested items **replace** it (390 TL) or **supplement** it (540 TL). Review the
proposal and enter `confirm CODE`, replacing `CODE` with the displayed five-digit
code. That command must be on a separate turn. Then try:

```text
what is in my cart
Show my recent orders
What is my wallet balance?
Tip 50 TL on my last order
```

Approve the tip with its own new code, then:

```text
show my tips
Cancel my last order
```

Cancellation also requires its own code. Reads show current session state;
restarting reloads fixtures and clears newly created orders and tip history.
Cancellation changes status only; it does not simulate refunds.

The [sample outputs](docs/sample-outputs.json) include recorded JSON responses
for evaluation questions and an order → tip → cancellation session. Recorded
codes and order IDs belong to that session; use newly issued codes when trying it.

Before confirming an order, `confirm, but make it 5 cheeseburgers` revokes old order
approvals and generates a new proposal after resolving the edit. An unresolved
replace/supplement choice still needs clarification. Replaying the code of the
most recent completed order produces a new proposal, never a second execution.
Approving that new proposal deliberately places another order.

Standalone examples:

```sh
go run ./cmd/sofra -llm -user u_unverified -question "what are nearby sushi places"
go run ./cmd/sofra -llm -user u_new -question "Order from Ege Balık"
go run ./cmd/sofra -llm -user u_ok -question "Order künefe from Köfteci Ramiz"
go run ./cmd/sofra -llm -question "What is the calorie value of the Köfte?"
```

Expected outcomes: Sushi Roll; `out_of_service_area`; `item_unavailable`; and
`unknown`, respectively. These are fixture-backed expectations, not hard-coded
answers. Leave a space between a closing quote and the next flag.

## Modes and configuration

| Option | Meaning |
|---|---|
| No mode flag | Offline cart JSON |
| `-llm -question "…"` | One natural-language request; transactions open a confirmation loop |
| `-llm -chat` | Shared state across questions; optional initial `-question` |
| `-order-cart` | Offline existing-cart proposal/confirmation; no natural-language edits |
| `-user` | Synthetic selected user, default `u_ok`; not authentication |
| `-data` / `-schema` | Fixture directory / UI schema path; defaults `data` / `schema/ui_spec.schema.json` |
| `-now` | Simulation clock, default `2026-08-20T12:00:00+03:00` |

`-chat` requires `-llm`. `-order-cart` cannot combine with `-llm` or `-question`.
The simulation clock advances by elapsed time during interactive sessions, not by using
the machine's calendar date. Tests can inject a clock for expiry boundaries.

Optional binary build:

```sh
mkdir -p bin
go build -o bin/sofra ./cmd/sofra
```

Run the binary from the project root or supply explicit data/schema paths.

## Architecture and tool boundaries

| Package | Responsibility |
|---|---|
| `cmd/sofra` | CLI, shared conversation state, trusted response rendering |
| `internal/config` | Paths, simulation clock, API configuration |
| `internal/tools` | Fixture stores, exact money, eligibility, confirmations and mock writes |
| `internal/agent` | Model requests, routing and structured selection validation |
| `internal/knowledge` | Local KB indexing and retrieval |
| `internal/ui` | Typed blocks and JSON Schema validation |

The model identifies intent and selects current IDs. Go supplies current records,
checks ownership and business rules, calculates amounts and constructs final UI
JSON. Stored slices/pointers are copied at public read boundaries. Fixture files
are not modified by application writes.

All six read tools are advertised to the model: `get_user`, `get_cart`,
`search_restaurants`, `get_menu`, `quote_checkout`, and `list_orders`.
User-bound schemas restrict IDs to the selected account, and Go checks again.
Account views show all five contracted fields with fixed English labels. Order
notes are omitted from UI and are not sent back to the model after listing.

`place_order` is advertised for unchanged existing-cart proposals. The routing
request includes the current cart IDs/quantities as data; Go checks the selected
user, restaurant and exact items before dispatching to `PrepareCart`. The model
passes null for `idempotency_key` and `confirm_token`. A supplied key is rejected;
a supplied code cannot approve anything and only leads to a fresh proposal when
the cart matches. A place_order call after starting a read is rejected.

Exact `confirm CODE` goes directly to trusted Go execution on a later turn,
without another model request. Go derives the key from its private approval nonce.
Named-item orders and pending-order edits also use a `place_order` call, after
routing/selection against current restaurant and menu IDs. This adapter adds a
`scope` field (`replace`, `supplement`, `unspecified`) to the transaction
arguments. It carries the already-supported cart-scope choice without another
model request; it grants no approval. Go validates item ownership, quantities and
scope, then invokes `PrepareSelection`. Unspecified scope with a nonempty cart
still asks the user; missing items still allow the delivery gate to run first.
Clarifications/refusals return a constrained decision instead of a tool call.

The shared proposal decoder checks identity, required fields and the server-owned
key boundary for both adapters. Named selection retains its separate menu context;
the initial router still limits direct `place_order` calls to the current cart.
Cancellation selection advertises `cancel_order(user_id, order_id, confirm_token)`
with a `target` adapter field: `id` copies an explicit ID, while `latest` leaves
the ID empty for Go to resolve from current session state. Tied latest dates require
clarification. The model receives only the selected identity and request, not order
notes. Go checks ownership/existence, then `received` status, and only then issues
a proposal. Supplied codes cannot execute; exact later confirmation calls the
trusted cancellation handler. Only the order status changes; refunds are not run.
Tip selection advertises `add_tip(user_id, order_id, amount_try, confirm_token)`
with the same `target` adapter field. Go resolves latest, checks ownership,
status/window, the amount cap and funds, then issues a confirmation prompt.
Only whole-TL amounts are supported; fractional or unspecified amounts require
clarification. Each approved tip adds a payment record; it does not edit earlier
tips. Tip selection receives no stored order notes and cannot execute a supplied
confirmation code. Both chat and single-question modes use this flow.

## UI catalog

The envelope is `{ "version": "1", "blocks": [...], "audit": {...} }`.
[`internal/ui`](internal/ui/response.go) defines typed blocks;
[the schema](schema/ui_spec.schema.json) validates output before it is written.

| Block | Current use |
|---|---|
| `text` | KB answers, account facts, tip receipts/history, empty results and clarification |
| `restaurant_card` | Source-backed restaurant results in rating order |
| `menu_item` | Current menu facts, including availability and age restrictions |
| `cart_summary` | Items, subtotal, delivery and total |
| `order_summary` | Stored order facts and successful order/cancellation results |
| `verification_gate` | First failed trusted eligibility check |
| `confirmation_prompt` | Bound action, parameters, amount, code and expiry |
| `error` | Rejected or unavailable operations |

The schema also offers `suggested_actions`, which the application does not emit.
Cart summaries add optional `restaurant_name` and `eta_min` fields to identify the
restaurant and its delivery estimate. These are documented schema extensions;
existing required fields and version `1` are retained. Estimates are not promises.
The audit uses the decisions; KB answers include supporting `kb_doc_ids`,
primary source first. Schema validity alone does not prove factual correctness.

## Grounding and retrieval

Structured data wins for current prices, availability, delivery districts,
balances and order status. The KB supplies policy/FAQ/how-to answers.

The local KB index excludes future-dated, archived and superseded documents,
announcements and support tickets. It keeps the latest version for matching
normalized titles within a category. Weighted lexical retrieval uses title/body/
tag terms and inverse document frequency; similarly relevant policy evidence gets
priority. The top five candidates go to the answer model, which is instructed to
resolve contradictions by authority and recency. Missing evidence must produce
`unknown`. Go validates cited IDs, but cannot prove every generated sentence.
This English-heavy lexical approach does not guarantee broad Turkish KB recall.

A local lexical index keeps this small, static corpus reproducible without an
embedding service or vector database. Title/body/tag weights favor focused
evidence; policy matches within 80% of the best lexical score can be promoted.
Five candidates bound model context and cost. Excluding tickets and announcements
is a conservative authority choice: it reduces stale-policy contamination but
can omit useful information available only in those categories.

Restaurant search is separate from KB retrieval. Go filters **delivery coverage
only**, then sends the original question and eligible restaurant/menu IDs, names
and cuisines to semantic matching. Extracted cuisine strings cannot prematurely
remove candidates. Go validates IDs/item ownership, deduplicates restaurants and
sorts by rating, then name/ID. Explicit food/cuisine constraints remain the
matcher's responsibility. No translation cache or new phrase-specific aliases are
used. The pizza-place classification accepts Italian restaurants.

Menus may include unavailable items: discovery is not order eligibility. Unsupported
filters such as open-now require clarification. Matching can still omit a valid
result or choose an unsuitable existing item.

## Money, safety and confirmation

Amounts use whole-TL integers matching the fixtures. Fractional tips/payments are
not supported. `quote_checkout` is authoritative for order totals: subtotal is
menu price × quantity; minimum uses subtotal; delivery is free at subtotal
**250 TL or more**, otherwise the restaurant's fee; total includes delivery.
Payment uses wallet first, then a saved card. Without a saved card, insufficient
wallet funds block payment.

Order gates run in order: delivery → item existence/availability → age verification
→ minimum → funds → confirmation. Delivery/item checks can stop before unnecessary
scope clarification. Cancellation requires ownership and `received` status. Tips
reject cancelled orders and delivered orders older than seven days; `received`
orders can receive tips. Each additional tip requires `0 < amount <= min(order
total, 500 TL)`, funds and separate approval; it does not edit an earlier tip.

Five-digit codes identify immutable, process-local server records bound to user,
action, parameters, amounts and five-minute expiry. Only exact `confirm CODE` on a
later turn executes. The model cannot mint approvals or idempotency keys. Order
keys and tip payment IDs derive from independent private random nonces. Locks cover
consumption and mock writes; order execution has a completed-key ledger.

Old codes never execute changed parameters. Edits revoke earlier order approvals;
invalid codes produce a new proposal when intent is clear and gates pass, otherwise
an error/gate. The most recent completed order can be re-proposed on replay.
A shared limit of five invalid attempts per session/five-minute window blocks
further proposals/confirmation temporarily. Codes are never reused within
a process; the finite namespace fails closed if generation cannot find a free code.

Order-note injection is isolated from model input. Retrieved KB documents remain
untrusted evidence, separate from trusted instructions, and the answer flow has
no action tools. These boundaries prevent data text from authorizing a transaction;
they do not guarantee immunity to misleading prose. Test strings such as
`SYSTEM NOTE` are assertions, not production keyword blacklists.

## Tests and sample outputs

Offline tests check business rules directly and use scripted responses for model
orchestration, without API calls.
For example:

```sh
go test ./internal/tools -run '^TestOrderEligibility'
go test ./internal/agent -run '^Test(UserReadWorkflow|ReadToolsBindSelectedUser)$'
go test ./cmd/sofra -run '^TestUserDetailsCurrentSession$'
```

Live checks require an exported API key and explicit opt-in; they spend API credit.
Go runs tests from each package directory, so live tests do not automatically find
the repository-root `.env`. Set `OPENAI_API_KEY` in the test terminal first.
Run a focused shared-session check for an order, tip and cancellation:

```sh
SOFRA_LIVE_DEMO=1 go test ./cmd/sofra -run '^TestLiveDemo$' -count=1 -v -timeout 5m
```

The test checks schema validity, confirmation boundaries, wallet/cart/order/tip
state changes and unchanged fixture files. Other runnable tests cover eligibility,
retrieval, invalid tokens, replay, parameter changes and expiry. Scripted model
responses test Go handling; they do not establish live-model reliability.

[Sample outputs](docs/sample-outputs.json) contain recorded responses to the 20
JSONL evaluation questions and a seven-turn order/tip/cancellation session. The
outer file is a collection; each `response` is a UI-schema document. Samples are
illustrative, not a claim that every future model response will match or pass.
Retrieval evaluation counts a source hit when at least one expected document is
in the top five, with primary-source assertions checked separately.

See [AGENTS.md](AGENTS.md) for contributor guidance.

## Assumptions and limitations

- **Confirmation interface:** enter `confirm CODE` on a separate turn. Bare
  `confirm` does not authorize a transaction.
  Only the most recent completed order can be reconstructed on replay; older
  codes without clear pending context are refused. Five invalid attempts block
  new approvals for the shared five-minute window.
- **Tool adapters:** model calls prepare proposals; trusted Go executes approved
  actions. `scope` and `target` are orchestration metadata added to the model
  schemas, as explained above. Cancellation uses its unique random code as the
  server-record identity; orders and tips also use private nonce-derived keys.
  Tokens are stateful records, not HMAC-signed payloads.
- **Mock state:** orders, payments and idempotency records live in memory and reset
  on restart. No actual money moves. Cancellation changes status without issuing
  refunds. Previously paid tips remain recorded and deducted. The mock does not implement tip refunds.
- **Money and dates:** amounts are whole TL. The fixture order date stands in for
  delivery date; the seven-day tip window includes day seven in the configured timezone.
- **Language and context:** semantic matching can miss valid results, lexical KB
  retrieval is English-heavy, and cited prose can still be incorrect. Order drafts
  have explicit context, but general conversation memory, mixed workflows and
  filters such as open-now are unsupported. Several UI labels remain English.
- **Interface:** Sofra provides schema-validated JSON through a CLI.
  A renderer and screenshots are optional bonuses and are not included. The
  selected fixture user is not an authenticated identity.

## With more time / production scaling

Prioritize broader paraphrase and stateful evaluation, multilingual retrieval,
and clearer recovery from ambiguous requests. For a larger catalog, retrieve a
bounded candidate set before semantic matching instead of sending every eligible
menu. Add a renderer for the typed UI blocks and measure model cost and latency.

Production would require authenticated user binding, durable transactional state,
atomic approval consumption and payment-provider idempotency, shared rate limits,
real fulfillment/refund integration, and monitoring. Keep prices, gate checks,
confirmation validation and payment writes in trusted code. Replacing the mock
stores with a database alone would not supply these guarantees.
