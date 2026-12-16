# AI Diagnostics

> **Question:** "What does the available router evidence suggest, and what should I check next?"
>
> **Route:** `/ai-diagnostics`
>
> **Reached from:** `ai diagnostics` directly below `configuration` in the activity rail, the command palette, or More on mobile.
>
> **Status:** The reading order below, ChatGPT account sign-in and Gemini account sign-in (when configured) are implemented; see [Implemented account sign-in](#implemented-account-sign-in). **Connect Claude organization** stays disabled. The API-key form still uses **Check endpoint** and has no draft/discard state. [Open the interactive mockup](../../reference/mockups/m17-ai-diagnostics-connection.html) (simulated; no provider requests).

## Proposed Connection & Model Flow

The operator should be able to tell at a glance **whether a provider is connected, how it was authenticated, and where the next review will go**. Account sign-in authorizes AI usage only. It never signs the operator into vyview or changes router permissions.

### Reading order

1. **Connection status**, directly below the page heading. Use a single full-width strip with a Carbon status symbol and text: `Not connected`, `Connected to ChatGPT via OAuth 2.0`, `Connected to Gemini via API key`, or `Connected to Custom endpoint · No API key`. Show a non-sensitive workspace/project label only if verified and useful. Place **Disconnect** on the right when connected. Disconnected is neutral, not a warning; show amber for action needed and red for failures. Announce state changes without moving focus.
2. **Connect an account** as one row per provider, in the order **Gemini**, **Claude**, **ChatGPT**: provider name on the left, then a one-line note on prerequisites and who pays, then the actions. Each row offers its sign-in where the router supports one (**Sign in with Google**, **Continue with ChatGPT**), a **Use a … key** shortcut that selects that provider in the API-key form and focuses the key field, and a link to the provider's key page (Google AI Studio, Anthropic Console, OpenAI Platform). Hide a sign-in the router hasn't configured, rather than showing a dead button; keep it visible but disabled, with the reason in the note, when only the dashboard session is missing. Claude has no sign-in. When Google sign-in isn't configured, the Gemini row carries collapsed setup steps. When connected, label this area **Change connection**; keep the active connection until a replacement succeeds, and say so while it is being verified. Use provider-required button copy and marks only where applicable, not provider-colored panels.
3. **Use an API key**, below account sign-in. Keep the existing provider selector, masked key input, and optional custom endpoint. **Verify API key** runs a model-list request against one resolved provider (`Verify endpoint` for a keyless custom server). This sends neither the prompt nor router context and does not run inference. Use adjacent progress/error text and retain focus for correction. The form's edits are a draft, not the active credential; show `Unverified changes` and block sending while the draft is pending. **Discard changes** restores the active connection without showing its credential.
4. **Review**, with the existing prompt presets, editable prompt, context preview, and data/charge disclosure. Allow drafting while disconnected. Neither verification nor account consent starts a review.
5. **Model and send**, the last control group before the result. Keep the **Model** label and selector visible, with `Connect a provider to load models` while disconnected. After loading, show `Select a model` rather than choosing a default. List the active connection's supported text models from a successful catalogue response; use provider display names and add model IDs when names collide. A catalogue is not a guarantee of inference entitlement. If no eligible models are returned, say so; if loading fails, offer **Retry model list** without asking the user to sign in again unless authorization actually failed. Put the destination and billing source next to **Send review**. Enable it only with a usable connection, a current model selection, a nonblank prompt, and a valid context preview when requested. A provider or credential switch clears the selection, preview confirmation, and previous result, but keeps the prompt draft. Attribute a completed response to the actual provider and model.

Use the [design system](../design-system.md): local IBM Plex, square controls, thin horizontal rules, and a readable single reading order. At desktop widths the account actions and API-key fields can each share a row; at narrow widths they stack in the same order, with **Disconnect** wrapping and the model selector occupying the full width. Use visible labels, at least 44 px controls, visible keyboard focus, a polite live region for progress, and a scoped alert for actionable errors. Avoid pop-up-only flows, colored status dots without text, truncated provider names, or auto-submission. The one exception: pasting a complete callback address (loopback origin with `code` or `error`) finishes sign-in at once, because provider codes are short-lived.

### Provider availability and billing

| Action | Enable only when | User-facing billing and fallback |
| --- | --- | --- |
| Claude (no sign-in) | Never on a self-hosted router. Anthropic [forbids third-party apps from offering Claude.ai sign-in](https://code.claude.com/docs/en/legal-and-compliance) or routing Free, Pro or Max credentials, and [Linked Billing](https://platform.claude.com/docs/en/manage-claude/oauth-apps/linked-billing) needs a registered back end with workload identity and a reviewed domain. Do not collect Claude.ai or Claude Code credentials. | `Anthropic doesn't let third-party apps sign in with Claude Free, Pro or Max plans. Use an Anthropic Console API key; usage is billed to that Console account.` Offer **Use an Anthropic key** and the Console key link. |
| **Continue with ChatGPT** | The installation supports OpenAI's documented [open-source ChatGPT plan flow](https://developers.openai.com/siwc/token-sharing-open-source), including a supported callback/handoff. A loopback callback lands on the browser computer, not the router. For remote installs, require the [documented local authorization and protected handoff](https://developers.openai.com/siwc/token-sharing-open-source/self-hosted-vms) or another officially supported flow. Do not enable the button on a router-only install until that path exists. | `Uses an eligible ChatGPT plan.` If the plan, workspace, or scopes don't qualify, reconnect with an eligible account or verify an OpenAI API key under separate API billing. This is a separate adapter for the [streaming Responses API](https://developers.openai.com/siwc/token-sharing-open-source/models-and-inference), not token substitution into chat completions. Preserve local response limits, cancellation and no-retry behavior; the [preview API](https://developers.openai.com/siwc/token-sharing-open-source/preview-limitations) does not accept `max_output_tokens`. |
| **Sign in with Google** | The operator configured their own [Google Cloud Desktop-app OAuth client and API-enabled project](https://aistudio.google.com/docs/oauth). Never reuse another product's client, such as Gemini CLI's. | `Requests use Google Cloud project {id} quota and billing, not a personal Gemini plan.` Without setup: `Google sign-in isn't set up on this router. A free Google AI Studio key is the quickest way to start.` plus the setup steps. |

An optional later **Connect OpenRouter** action could use its [PKCE-to-key exchange](https://openrouter.ai/docs/guides/overview/auth/oauth); it is not one of the three direct provider buttons and does not use any existing Claude, ChatGPT, or Gemini subscription.

### State and credential rules

| State | Status / next action |
| --- | --- |
| No active connection | `Not connected`; show both paths. No model request until the user starts verification or completes supported consent. |
| Consent or verification pending | Name the provider and operation; allow **Cancel**. Reject late results for canceled or superseded attempts. If replacing a connection, identify the still-active provider separately from the pending action. |
| Connected, catalogue loading / unavailable | Keep `Connected to … via …` if the credential remains valid. Model control says `Loading models…` or `Models unavailable` with a retry. Only a successful authenticated check establishes an API-key connection. An empty successful catalogue is not an authentication failure. |
| Sign-in denied, verification fails, or account ineligible | Explain the specific recovery with sanitized copy. Do not show a new connection or list stale models. After a failed replacement, offer retry or discard; the previous valid connection remains active. |
| Expired or revoked connection | `Reconnect to {provider}`; clear models, block sending, and preserve the draft. A refresh may happen as part of an explicit provider operation, never as a review retry. |
| Disconnect / dashboard sign-out | Invalidate pending operations and clear local credentials, models, preview confirmation, and result. Do not sign the operator out of their provider account. Explain how to revoke upstream access when local disconnect does not revoke the provider grant. |

- Keep one active connection per authenticated dashboard session, never router-wide. Limit pending attempts and expire them. Use server-side ephemeral storage for credentials needed across an OAuth redirect; API keys remain page/request-scoped. No secrets in URLs, browser storage, router configuration, process environment, or logs. If a provider requires a credential handoff, specify and review that transport and storage separately before enabling it. An authorization code is the callback exception: redact callback query strings from logs and redirect immediately to a clean URL after consuming the code.
- Use a supported provider-specific authorization-code flow with S256 PKCE, single-use state bound to the dashboard session, nonce and ID-token validation for OIDC, and exact registered callbacks. Initiation and disconnect are explicit session-bound actions; callbacks consume only their bound state. Derive redirects from approved configuration, not request-supplied origins. No credentials sent to a different provider or custom endpoint; no OAuth login on unauthenticated or insecure dashboard deployments. Never expose a router publicly just to receive a callback.
- Keep provider calls server-side. Only explicit **Send review** can transmit a prompt or router snapshot. Retain the existing context allowlist, same-origin protections, cancellation and request budgets. No provider tools, shell commands, or writes to VyOS.
- Release checks: exercise connected and disconnected states at desktop and mobile widths; verify keyboard order and announcements; cover denied, expired, wrong-session and replayed callbacks, canceled/stale checks, empty and failed catalogues, and disconnect. Demonstrate that authorization and model discovery send no diagnostic evidence and that one explicit review goes only to the selected destination. Validate supported providers on an appropriate test account and verify the private callback or handoff before enabling any button.

## Implemented Account Sign-In

Account sign-in needs a signed-in dashboard session (`-auth vyos` or `-auth mtls`); with `-auth none` the buttons stay disabled and say so. `-ai-accounts=false` turns it off.

```mermaid
sequenceDiagram
    participant B as Operator browser
    participant V as vyview (router)
    participant P as Provider
    B->>V: POST /api/ai/oauth/start {provider}
    V-->>B: attempt id + authorize URL (state, nonce, S256 challenge)
    B->>P: open authorize URL in a new tab, approve
    P-->>B: redirect to http://127.0.0.1:<port>/... (fails to load)
    B->>V: POST /api/ai/oauth/finish {attempt, pasted address}
    V->>P: exchange code + verifier, verify ID token
    V-->>B: connection status (no tokens)
```

- **Handoff:** the provider redirects to a loopback address on a random port in `49152`–`65534` (`/auth/callback` for ChatGPT, `/` for Google). That address lands on the operator's own computer, so the tab fails to load; the operator pastes its address into **Address from the failed tab**. The router keeps the PKCE verifier, state and nonce. The router is never exposed to receive a callback.
- **Attempts:** single-use, bound to the dashboard session, one pending per session, `32` in total, expiring after `10` minutes. `start` returns `expires_in`; the panel counts down, turns amber in the last minute and closes the attempt at zero. The provider's own code may expire sooner, so the panel asks for an immediate paste and focuses the field when the sign-in link opens. Wrong-session, replayed, expired, denied, wrong-host and state-mismatched callbacks are rejected. **Cancel** discards the attempt.
- **Tokens:** held only in process memory per dashboard session; never sent to the browser, written to disk, logged or put in URLs. Dashboard sign-out and session expiry drop them; idle accounts are pruned after `12` hours. **Disconnect** revokes the provider grant where the provider supports it and reports when it could only forget it locally. An `invalid_grant` refresh shows `Reconnect to {provider}` (HTTP `409`).
- **ChatGPT:** follows OpenAI's open-source plan flow with dynamic client registration (`client_id=dynamic_agent_client`, `agent_name_hint=vyview`); the issued client is reused per dashboard user. Requires the `chatgpt.tokens.use.direct` scope and a verified RS256 ID token (issuer, audience, expiry, nonce, subject; a changed subject is rejected). Models come from `/models` entries with `visibility` `list`. Reviews use the streamed Responses API with `store:false`, stop at a `64 KiB` answer and mark it truncated. Plan-limit and plan-unavailable errors, including `subscription_sharing_user_not_eligible` and `subscription_sharing_usage_limit_exceeded` from the token exchange, have their own messages pointing to an OpenAI API key.
- **Gemini:** the panel warns that Google shows an "unverified app" notice for the operator's own client. Enabled only with `-ai-gemini-oauth-client <Desktop-app client JSON>` and `-ai-gemini-project <project ID>`. Requests carry `X-Goog-User-Project`, so they use the project's quota and billing. Models are those supporting `generateContent`; reviews cap output at `4096` tokens and mark `MAX_TOKENS` as truncated.
- **Not verified against live providers:** the flows are covered by fake-provider Go and browser tests only.

## Current Prototype

- **Connection at the top:** transient password-style API key field, provider/endpoint selector, and model selector. **Check endpoint** authenticates a model-list request before enabling the model selector. No completion or router context is sent by this check.
- **Provider detection:** recognize distinctive Anthropic, OpenRouter, OpenAI project/service-account, Gemini and Groq key prefixes. Generic `sk-` and other ambiguous keys require explicit selection; never try a key against multiple providers.
- **Providers:** OpenAI, Anthropic, Google Gemini, OpenRouter, Groq, DeepSeek and Mistral, plus custom OpenAI-compatible endpoints. Completion requests use Mozilla's `any-llm-go`; Gemini uses its documented OpenAI-compatible API. Anthropic model discovery uses its native model catalogue.
- **Custom endpoints:** enter an HTTP(S) API base URL, including its version path. For example, an Ollama server can use `http://localhost:11434/v1`. The destination is reached from the router; `localhost` means the router, not the browser. Local/private destinations are explicitly supported. Keyless custom servers are allowed. Redirects, embedded URL credentials, query strings and fragments are rejected; normal system TLS certificate verification remains enabled.
- **Models:** populate only from a successful endpoint response; no static fallback models or automatic provider switching. Discovery does not guarantee every listed model supports text completion or is authorized for the current account. Changing the key, provider or endpoint invalidates the selection.
- **Review:** Security review, Optimization review and Health review buttons populate an editable prompt. The operator can replace it with any custom prompt. No prompt runs automatically.
- **Context:** included with every review. **Preview context before sending** is unchecked by default. When checked, show the exact snapshot and a **Refresh context** action before submission. A signed context token binds submission to the displayed snapshot and expires after 10 minutes; expired or modified context is rejected.
- **Response:** plain text, identified by provider and requested model, with an advisory-only notice. Render provider text as text, never executable HTML. State output truncation explicitly. There are no tools, shell commands, configuration writes or apply buttons.

## Data Sources & Cadence

Build an allowlisted snapshot on demand, not from rendered pages or an unfiltered configuration dump:

- Latest collector timestamp, available CPU, uptime, load, memory, temperatures and measured thresholds, fan RPM, power watts, and conntrack capacity.
- Numbered anonymous interfaces: administrative/link state, MTU, measured speed, current bit rates, and cumulative error/drop counters where present. These numbers are not OS interface names.
- Configured firewall zone count and IPv4/IPv6 base-hook default actions/rule counts. These summarize configuration, not active enforcement.
- Observed ASK2 flow capacity, DPAA port count, WireGuard fast-path counters and CAAM driver count only when supplied by actual sources.

Omit missing measurements and preserve measured zeros. Do not send interface names, device/host/user names, IP or MAC addresses, descriptions, keys, raw configuration, logs or commit history. This limited snapshot cannot establish comprehensive security or diagnose historical trends.

## UX & Security Constraints

- API keys, prompts, context and responses are not stored in URLs, browser storage, router configuration or server logs. The key exists in the page and in the active backend request; page navigation clears transient sensitive state. Do not read provider credentials or destinations from the router's environment.
- Prompts are sent as entered. Warn operators not to paste secrets or identifying information, name the destination, disclose provider charges, and require an explicit **Send review** action.
- Preserve the existing same-origin CSP. Browser requests go only to vyview; the backend contacts the chosen endpoint. Use HTTPS or an SSH tunnel for the dashboard. HTTP custom endpoints transmit credentials and context without encryption.
- `POST /api/ai/models` and `POST /api/ai/review` are narrowly scoped read-only analysis exceptions, not mutation routes. They inherit dashboard authentication, require same-origin JSON requests with a custom header, and require the session CSRF token for cookie-authenticated users. See [Security & MCP](../../architecture/security-and-mcp.md#ai-diagnostics-disclosure-boundary).
- Bound concurrency to two outbound requests, request bodies to 64 KiB, context to 32 KiB, prompts to 8,000 UTF-8 bytes, model catalogues to 2,000 entries/20 pages, upstream response reads to 2 MiB, and returned review text to 64 KiB. Model discovery times out after 20 seconds; reviews after 120 seconds, with a 4,096-token output budget.
- Disable duplicate submissions; never automatically resend a potentially billable completion. **Cancel request** cancels the HTTP operation, but cannot guarantee the provider stops billing work already started.
- Keep unavailable, authentication, catalogue, request and transport errors explicit. Never echo upstream errors that could contain credentials. Do not refresh this page through SSE; that would disrupt key, model, prompt and preview state.
