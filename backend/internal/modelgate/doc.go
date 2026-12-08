// Package modelgate is the low-coupling model gateway: one unified
// Provider interface over the OpenAI, Grok (xAI), Claude (Anthropic) and
// DeepSeek upstream protocols.
//
// Design boundaries (see docs/design-lock-checklist.md §4-§5):
//
//   - Official direct and relay channels differ only by Config.BaseURL and
//     Config.APIKey. Routing (exactly one effective route per model),
//     billing, queueing, retries and persistence stay in the caller
//     (httpapi / worker); this package never retries on its own.
//   - Every failure is a *Error carrying an Acceptance classification:
//     NotAccepted (upstream explicitly rejected, or the request provably
//     never left this process) is the only state in which resubmitting is
//     safe; Accepted means the upstream took the job and only querying /
//     partial-output settlement may follow; Unknown means acceptance
//     cannot be confirmed (timeout, dropped connection, unstructured
//     gateway 5xx) and the caller must park the task for reconciliation
//     instead of resubmitting.
//   - Usage is normalised into disjoint buckets so billing never
//     double-counts cache or thinking tokens. See Usage.
//
// The package depends only on the standard library.
package modelgate
