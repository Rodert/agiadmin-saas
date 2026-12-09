// Package modelhub is the independent model-channel module: channel
// management (one upstream account serving many models), upstream catalog
// fetch and model mapping (public vs upstream names), multi-channel
// scheduling (priority/weight/health/cooldown/failover) and pricing modes
// (usage vs per-request).
//
// The rest of the backend only uses the small surface in this package:
// available-model listing, pricing queries, chat execution returning usage,
// route picking/reporting for image tasks, and the platform-admin channel
// management functions. Tenants, payment, tasks and the points ledger never
// read the channel/channel_spec tables directly. See README.md.
package modelhub
