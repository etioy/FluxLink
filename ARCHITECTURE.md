# FluxLink Android architecture and technical contracts

Date: 2026-11-29 (Asia/Calcutta). Origin: **Phase 1 architecture/source map**. Phase 2A-2C and Phase 3A-3C source changes and validation limits are recorded in `DEVELOPMENT_PROGRESS.md`; this document's pre-Phase-2 traces remain historical where they differ from the current source.

Upstream: `https://github.com/StrStark/advance-download-manager.git`.
Source baseline: `6da777d970e97945d71a39711c5dc85c108a0095`, preserved by `upstream-baseline-v0.2.0`.
Development branch: `fluxlink-android`.
Initial local documentation preservation commit: `a2e93844546939c6ca6d02baba7ea1691a71af4a`.

Follow `AGENTS.md` and `local-development/SECURITY_REMEDIATION_PLAN.md`. This document defines implementation contracts; it does not implement later security requirements. Section 1 is the pre-Phase-2 source snapshot; Phase reports and the progress log describe subsequent source changes. **Current** means observed in the cited revision, not runtime-tested. **Target/MUST** means a proposed FluxLink requirement for later authorized work. No framework replacement is proposed: retain Go, Kotlin, Svelte, native Android APIs and the local HTTP interface.

## 1. Pre-Phase-2 source architecture

### 1.1 Runtime and packaging map

```mermaid
flowchart TD
  Activity[MainActivity / Android WebView] --> UI[Embedded Svelte frontend]
  Activity --> Native[Engine singleton / gomobile]
  UI --> API[Loopback HTTP RPC + SSE / internal/httpapi]
  Native --> Mobile[mobile/mobile.go]
  Mobile --> API
  API --> Service[internal/service]
  Service --> Core[internal/core Manager + runner + Store]
  Service --> Router[internal/netpath Router]
  Router --> Direct[internal/nettransport direct HTTP]
  Direct --> Links[internal/links / NDK bind]
  Network[NetworkMonitor / ConnectivityManager] --> Mobile
  Mobile --> Links
  Core --> Events[Hub events + Kotlin Listener]
  Events --> FGS[DownloadService / Notifications]
  Core --> Files[Public Download/ADM partials + completed files]
  Core --> State[Private engine/state.json]
```

Source evidence:

| Component | Actual responsibility and source anchor |
| --- | --- |
| Kotlin application shell | `android/app/src/main/java/io/github/adm/AdmApp.kt` creates notification channels. `MainActivity.kt:50-94,103-149` starts Engine, configures WebView and loads the returned URL. |
| Process engine owner | `android/app/src/main/java/io/github/adm/Engine.kt:21-55` owns a process-wide engine URL, calls Admmobile.start, then starts NetworkMonitor and registers its Listener. It currently chooses public Download/ADM and private filesDir/engine. |
| Go Android entry | `mobile/mobile.go:78-133` constructs Store/Manager/service, attaches them, creates a random token, binds `127.0.0.1:0` and serves embedded `dist`. `Listener` bridges service/progress/completion/network events back to Kotlin. |
| HTTP adapter | At the Phase 1 snapshot, `internal/httpapi/httpapi.go:40-111,144-299` served UI, ping, RPC, SSE and server-oriented file download, with cookie/query-token and optional Basic Auth. Phase 2C removed file serving and Basic Auth/server configuration while retaining the Android token-authenticated RPC/SSE API. |
| Shared use-case service | At the Phase 1 snapshot, `internal/service/service.go` included platform launchers and updater functionality. Phase 2A removed updater calls; Phase 2C removed desktop file launchers and extracted disk-space support; Phase 3B/3C removed proxy/Xray operations. Shared engine and network-link operations remain. |
| Engine state/scheduling | `internal/core/manager.go:145-224,310-432,646-692` loads/restores jobs, schedules runners and emits updates. `runner.go` performs probes/ranges/streams; `limiter.go` is a shared mutable token bucket. |
| Routing and binding | `internal/netpath/netpath.go` selects links and creates cached direct clients through `internal/nettransport/transport.go`. `internal/links/links.go` installs socket Control; `internal/links/bind_android.go` calls android_setsocknetwork. |
| State and file data | `internal/core/store.go:20-65` reads/writes plaintext JSON with temp/sync/rename; `types.go:63-67` derives paths from Dir/Filename; `runner.go:113-139` writes partials; `manager.go:778-784` finalizes. |
| Frontend bootstrap | `frontend/src/main.ts` waits for Android API initialization before mounting App. Phase 2C removed Wails/server/mock backend detection; initialization reports failure instead of displaying a mock. |
| Frontend state | `frontend/src/lib/store.svelte.ts`, functions resync/init, applies GetState and job/progress/batch/settings/links events and resyncs after event reconnection. Browser/update/desktop clipboard handlers were removed in Phases 2A-2C. |
| Native background work | `DownloadService.kt:31-115` starts foreground dataSync notification, acquires CPU/Wi-Fi locks, handles Pause All, stops when idle and handles timeout; `Engine.kt:46-55` starts/stops service in response to active jobs. |

Packaging is source-defined, not executed: `scripts/build-android.sh:23-34` builds frontend/dist, copies into mobile/dist for go:embed, and binds `./mobile` into `android/app/libs/admmobile.aar`. `android/app/build.gradle.kts:69-73` consumes that AAR plus AndroidX core/activity. Existing script uses Bash and is not an approved Windows build path. AAR/APKs and actual merged manifest are unverified. Retain this asset-to-AAR-to-Android relationship in later native PowerShell orchestration.

### 1.2 Source-derived clarifications and gaps

- The local HTTP adapter is mandatory Android infrastructure. The separate standalone server entry point was removed in Phase 2C; `internal/httpapi`, `Hub`, `mobile/mobile.go` and the embedded Android assets remain.
- Current mobile Start calls service.Attach/Manager.Start before the listener, server and NetworkMonitor are ready. Manager.Start calls kick; recovery can schedule early (`mobile/mobile.go:109-128`, `Engine.kt:36-39`, `manager.go:145-173`). There is no secure startup barrier.
- The token is currently 16 random bytes encoded as hex (`mobile/mobile.go:318-324`), reusable via query/cookie for engine lifetime, not a consumed one-time bootstrap credential. Target requires a new 256-bit capability and no query/cookie acceptance.
- No explicit per-network DNS resolver appears in `netpath`, `links`, direct transport or NetworkMonitor. Binding is installed as net.Dialer.Control; this does not establish that Go's earlier hostname resolution uses that network. DNS route correctness is **unverified**, not implemented by Kotlin's address enumeration.
- Fewer than two selected links are replaced with nil/default routing (`netpath.go:53-55`); core also has a default-client fallback (`routes.go:36-49`). A single explicitly selected link is therefore not reliably represented by a bound Route in this path.
- The scheduler enforces MaxActive and per-batch MaxParallel/Sequential (`manager.go:646-692`); runner caps workers per job. **PerHostLimit is defined/defaulted but no enforcement was found**: repository references are the type, default and frontend state/mock (`types.go:86`, `manager.go:101`). MaxIdleConnsPerHost is an idle pool setting, not an active-worker host quota. Plan language about preserving per-host limits means implementing the intended constraint, not assuming it already works.
- Routes are captured at runner startup. SetLinks replaces the provided link list and emits an event; it does not directly update existing runner route sets or cancel their pooled sockets (`mobile.go:170-179`, `runner.go:83-90`). Current failover is error-driven within that fixed set, not a full live-network policy engine.
- Route allocation is round-robin; adaptive behavior is range subdivision/work stealing (`routes.go:99-111`, `runner.go:249-279`). Per-route speed exists, but no measured speed-weighted scheduler is implemented.
- Shared URLs are queued in Go before a UI client exists (`mobile.go:184-199`), and RPC PendingURLs exists; Android HTTP frontend currently returns an empty list from pendingURLs (`api.ts`, createServerBackend). Target must connect this path so early shares are not silently missed.
- Pause requests cancellation without waiting for workers to finish (`manager.go:443-467`). A truthful future UI must distinguish requested pause from a completed durable checkpoint.
- Manager persists once per second and emits progress every 400 ms; persist ignores Save errors (`manager.go:198-240`). Store corruption is renamed and treated as empty state (`store.go:31-34`). Those are current behavior, not acceptable silent recovery semantics for protected state.
- Router.Close exists, but no caller was found in production shutdown paths; NetworkMonitor has no general stop/unregister for its observer. These cleanup obligations must be explicit, not assumed from mobile.Stop.

These clarifications refine implementation contracts without rewriting the historical audit or claiming new fixes. F01-F13 remain open.

## 2. Proposed FluxLink architecture

```mermaid
flowchart TD
  UI[Svelte Android interface] -->|Bearer RPC / fetch-stream SSE| API[Authenticated 127.0.0.1 ephemeral API]
  UI <-->|Exact-origin main-frame messages| Activity[Kotlin MainActivity / WebView]
  Activity --> Owner[Kotlin Engine lifecycle owner]
  Owner --> Mobile[gomobile entry / startup barrier]
  API --> Service[Android use-case service / sanitized DTOs]
  Service --> Core[Existing Go manager / adaptive runner / limiter]
  Core --> Router[Direct per-network HTTP clients]
  Router --> Bind[Go socket Control / NDK network binding]
  Router <-->|Network-specific DNS / live generation| Monitor[Kotlin NetworkMonitor]
  Owner --> Monitor
  Owner --> FGS[Foreground DownloadService / notifications]
  Core --> Storage[Private seekable staging / completed files]
  Core --> Persist[Versioned durable snapshot / Kotlin Keystore boundary]
  Storage --> Export[Kotlin export broker / SAF or MediaStore]
  Mobile -->|sanitized events + native callbacks| API
```

Retain the current engine algorithm and thin adapters; no new server framework, database framework, dependency-injection framework, replacement frontend, VPN framework or download engine is justified. Use Go's HTTP/synchronization/filesystem facilities and Android APIs. A small reviewed AndroidX WebKit dependency is permissible only if required to implement an origin-verifying message listener; it is a future dependency decision, not installed or version-selected here. Avoid broad JavascriptInterface fallbacks: Android documents that they expose methods to every frame without caller-origin verification in its [native bridge guidance](https://developer.android.com/privacy-and-security/risks/insecure-webview-native-bridges).

Separate three data models: private engine/persistence state (URLs, validators, segment map and protected credential references); sanitized UI DTOs (job ID, filename, redacted source display, progress, policy/blocked reasons); native-only OS resources (Network objects/handles, Keystore keys, content URI grants). Never serialize private engine state wholesale into the UI simply because both run in one application.

Do not require a live WebView for transfer control. Kotlin owns process/service/network resources; Go owns jobs, worker state and scheduling; Svelte displays state and requests user intent. File export is an independent native operation after network completion. All callbacks are bounded, cancellable where needed, and must not cross language boundaries while manager/router/global engine locks are held.

## 3. Component dependency map and mandatory ownership

| Retained component | Target dependencies and ownership | Dependency to cut / invariant |
| --- | --- | --- |
| `internal/core` | Standard-library-oriented engine, Router interface, persistence interface; owns jobs/ranges/limits and uses the direct fallback from `internal/nettransport` | No proxy/update/browser/desktop imports; do not replace Manager/runner with Android DownloadManager. |
| `internal/netpath` | core.Route + links + `internal/nettransport` direct clients | Proxy routing is removed in Phase 3B/3C. Network-aware resolver/native mapping and route failover remain future work; direct transport explicitly has no proxy. |
| `internal/links` | Current native network snapshots and NDK CGO bind | Preserve bind_android.go and Android unsupported-CGO failure. No default interface enumeration until native snapshot is initialized. |
| `internal/service` | Core, batch, direct routing, local version and network-link operations | Proxy/updater and desktop platform launchers are removed; DTO and state security work remains. |
| `internal/httpapi` | Android service, mandatory auth, bounded dispatch, bundled assets, event hub | Retain; remove Basic Auth/remote-server configuration and /api/file. No arbitrary path or native-handle parameters. |
| `mobile` | Owns Go lifecycle/embedded assets; interfaces to native network/persistence/service and HTTP | Remove installer listener and update-dir setup. Pair gomobile/gobind revisions; generated AAR types must be regenerated later. |
| `Engine.kt` | Process owner, initialization/readiness/shutdown coordination, Listener, native adapters | No APK installer or public download-root setup. Preserve service independence from Activity. |
| `NetworkMonitor.kt` | ConnectivityManager callbacks and eligible cellular request; live Network map + DNS work | Consent, VPN/lockdown policy, lifecycle cleanup; handles never trusted from JavaScript or restored literally from disk. |
| `DownloadService.kt`, `Notifications.kt`, `AdmApp.kt` | Foreground status, user pause/resume actions, lock/notification lifecycle | No boot/autostart workaround; respect OS timeout/start constraints and avoid claiming endless background execution. |
| `MainActivity.kt` | Exact-origin WebView/bootstrap, explicit user share/picker/native commands | Narrow message schemas; no installer arbitrary path intent, no frames/remote scripts. |
| Svelte App/components/lib | Existing queue/batch/segment/stats UI, Android-only API client, safe inputs/DTOs | Browser/updater/proxy/desktop/server/mock production branches are removed; Connections and speed indicators remain. |
| Private persistence / export adapters (new small units) | Keystore-backed encryption and native content resolver; standard APIs | No replacement engine or generic storage framework; seekable local staging remains in Go. |

Current first-party core/network logic mostly uses the Go standard library. Wails and proxy/Xray source consumers have been removed, but their modules may remain declared in `go.mod`/`go.sum`. Those manifests and frontend/Android dependency files were not changed. Future pruning must verify runtime AND tool/test graphs, not guess module ownership. Keep x/mobile and necessary build-tool indirects; preserve AndroidX core/activity and the existing Svelte tool/font assets until evidence shows them unused. Go module discovery can retain archived tagged source; preserved unwanted source must be outside active package discovery, not an ordinary archive directory of `.go` files inside the module.

Preserve MIT LICENSE, original copyright headers, Gradle wrapper Apache material, icon/font and retained dependency notices. Do not rename module/application identity or raise minSdk 26 as part of this contract step. All future implementation/builds use Windows/PowerShell/VS Code, verified Windows SDK/NDK/JDK/Go/Node and gradlew.bat; no Ubuntu/WSL/Docker/Bash orchestration.

## 4. Download lifecycle

### 4.1 Current end-to-end source trace

1. Svelte AddDialog accepts URL/name/directory/connections/headers. Its effect probes after a 350 ms debounce; `submit()` calls api.addDownload with probe size and selected options (`frontend/src/components/AddDialog.svelte`). Pasting/sharing opens this dialog or BatchDialog, not necessarily an immediate download.
2. `api.ts:132-143` sends a JSON argument array to `POST api/call/AddDownload`; current auth rides the cookie set by the initial WebView URL. Handler decodes up to 16 MiB and dispatches to service.AddDownload -> Manager.Add (`httpapi.go:53-64,203-211`; `service.go:241`; `manager.go:310-323`).
3. `newJobLocked` accepts HTTP(S), chooses/expands Dir, sanitizes a filename, clamps connections to 32, assigns an ID and sets queued or paused (`manager.go:382-432`). Add emits a job event, marks dirty and kicks the scheduler; this response is not a durable commit acknowledgement.
4. `schedule()` respects active-job and per-batch limits, changes queued to probing, constructs runner and starts it (`manager.go:646-692`). Batch submission uses AddBatch and per-item AddRequests, with invalid entries currently skipped (`manager.go:325-379`).
5. Runner copies job state, obtains a route set and probes (`runner.go:73-109`). Probe tries HEAD then ranged GET if necessary; records size, range support, filename, final URL, ETag and Last-Modified (`probe.go:32-109`). Multi-route probe returns the first successful result while collecting later failures (`routes.go:164-205`). It does not validate all successful representations against each other.
6. Runner decides fresh/resume based on offsets, size/range support and ETag mismatch, creates partial file and publishes downloading state (`runner.go:95-139`, `manager.go:694-713`). Known-size resumable jobs use segmented mode unless SingleConn is set; other jobs stream and restart from zero.
7. Segmented mode preallocates/truncates, restores or splits ranges and launches bounded workers (`runner.go:146-210`). Each worker takes an unowned range or splits a large active remainder; fetchOnce sends Range/If-Range and validates status/range start. copyInto waits on limiter, writes at offset and increments segment/job/route counters (`runner.go:216-395`).
8. Range errors retry with bounded backoff. A route can be dropped and its remainder reassigned if another live route exists; other errors fail the runner. A server ignoring ranges triggers SingleConn=true and queue restart (`runner.go:216-244,295-348`; `manager.go:748-754`). Stream code truncates at start of each attempt (`runner.go:426-463`).
9. Progress snapshots every 400 ms flow Manager -> mobile events -> Hub SSE -> Svelte store, while aggregated Kotlin Listener callbacks update the notification (`manager.go:787-823`; `mobile.go:283-314`). State writes occur every second while active/dirty, separately from full-file sync.
10. Runner syncs file, finishes, and Manager renames partial to final path, marks completed and emits job then job:done (`runner.go:136-143`; `manager.go:731-784`). Native Engine media-scans and shows completion; frontend offers explicit Open. Ordinary completion does not automatically execute content (`Engine.kt:82-85`, `Notifications.kt`, `MainActivity.kt:188-213`).

### 4.2 Target lifecycle and acknowledgements

Keep this execution pipeline, but apply policy before **any** probe or download. URL edits must not trigger credential-bearing or cleartext/LAN requests before the matching user consent. Probe and actual download use the same redirect, network, DNS, TLS and credential rules; metadata discovery is not a policy bypass.

| Transition | Required target behavior |
| --- | --- |
| Submit -> accepted | Validate policy/schema; allocate private job/file identity; commit encrypted job metadata before acknowledging durable acceptance. Repeated AddDownload with the same clientRequestId returns the original job, not duplicates. No secrets echoed. |
| Accepted -> queued/paused | Persist user desiredRun separately from transient readiness/blocked reason. Keep baseline status vocabulary queued/probing/downloading/paused/completed/failed and add explicit waitReason/desiredRun fields, rather than confusing user pause with network/credential wait. |
| Queued -> probing | Requires initialized engine, valid policy/current network generation, service readiness and resource budgets. Waiting jobs must not spin/reprobe while prerequisites are absent. |
| Probing -> downloading | A consistent authorized representation, valid partial ownership and route eligibility are established first. Never reapply original credentials blindly to FinalURL. |
| Downloading -> pause requested | Cancel worker contexts; report pending checkpoint until workers stop and a durable snapshot succeeds. User pause sets desiredRun=false, so automatic link recovery never overrides it. |
| Interrupted -> waiting | Quiesce affected workers, preserve durable ranges, set a typed reason (network, consent, credential, storage, service readiness) and wait for an authorized event. No unrequested fallback route. |
| Resume -> probing | Revalidate credentials, policy, local file and remote representation. Strong validator mismatch/insufficient identity means safe restart after protecting other files; do not combine inconsistent bytes. |
| Downloading -> completed | Flush bytes, safely finalize without overwrite and commit completion/reconciliation record before reporting durable completion. Network completion does not mean export completed or content authenticity verified. |
| Completed -> export | Native export uses a separate state machine; failures do not change completed transfer to failed or cause a re-download. |
| Remove | Stop/wait for relevant workers; delete only owned managed files selected by explicit action; treat exported user-owned documents separately. Never accept an arbitrary delete path. |

Parallelism target: retain job/batch caps and max 32 workers per job; implement a bounded global connection budget and real per-origin active connection semaphore covering probes/retries/redirect destinations as well as range workers. Acquire permits in one consistent order, release on cancellation/error and avoid holding one origin permit while waiting indefinitely for another during redirects. Idle pool size is not enforcement. Numeric defaults may retain existing values where meaningful (MaxActive 3, default connections 8, intended per-host 16), but enforce documented maxima and test them before release.

One selected bound network remains bound; multiple permitted networks share workers and adaptive ranges. Known small/non-resumable/unknown-length resources may be limited to a single stream and cannot promise simultaneous-link throughput. Preserve that correctness fallback and explain it in UI. No optimal speed or sum-of-link-throughput guarantee is made.

## 5. Network routing lifecycle and policy

### 5.1 Current acquisition -> DNS -> binding -> allocation trace

1. After Go start, Kotlin NetworkMonitor.start registers an INTERNET callback including VPN visibility. Capabilities/properties/loss callbacks update maps and `push()` constructs JSON with id/net handle/interface/kind/addresses (`NetworkMonitor.kt:31-57,86-125`). There is no dedicated Wi-Fi acquisition request: connected Wi-Fi is observed.
2. Go listener registration invokes OnMultiLinkChanged from current settings; Kotlin calls NetworkMonitor.setMultiLink. If enabled it requestNetwork's INTERNET cellular transport and holds its callback until disabled (`mobile.go:154-163`, `Engine.kt:78-79`, `NetworkMonitor.kt:62-81`). This asks Android to keep cellular alongside Wi-Fi; it does not prove both are available/allowed by carrier/OS.
3. `Admmobile.setLinks` -> mobile.SetLinks parses snapshots -> links.SetProvided; UI receives links event. There is no explicit capabilities-ready/consent generation, DNS callback, or general observer stop method.
4. At runner startup Router.Routes selects active links and substitutes the default route if fewer than two exist. Empty configured selection currently means all non-VPN links (`internal/netpath/netpath.go`).
5. Router.client caches direct clients by link ID/name/handle. Clients use `internal/nettransport.NewDirect`; when a link is present, `Dialer.Control` uses `links.Control`. After socket creation, that callback uses `syscall.RawConn.Control` to call bind -> android_setsocknetwork before connect (`nettransport/transport.go`; `links/links.go`; `links/bind_android.go`). A zero handle/bind error returns an error; no-CGO implementation returns ErrUnsupported. The core fallback client also uses the explicit direct builder rather than inheriting environment proxy settings. Network-specific DNS is still not implemented.
6. Route set probes every selected route, then worker count is min(max(connections,1)*aliveRoutes,32). Initial ranges have minimum split sizing of 1 MiB; route.pick round-robins workers. Work stealing splits an active remaining range only when at least two minimum pieces remain (`runner.go:19-22,146-210,249-279`). Bytes are counted on successful file WriteAt, not on all received/OS traffic.
7. A failed route is dropped if another remains; startWorker releases its unfinished segment and launches work on another route. Last-route failures fail the job; newly available networks are not dynamically added to that fixed route set (`routes.go:115-128`, `runner.go:216-244`).

### 5.2 Target selection and consent contract

| Mode / condition | Authorized routes and required outcome |
| --- | --- |
| `system` (initial default) | OS-default route, including its VPN policy. Attribute as system/default; do not falsely call it Wi-Fi+cellular or bind beneath VPN. No extra cellular keep-alive request solely for idle UI. |
| `selected` | Explicit live logical link selections; each route binds to its corresponding network. One selected link stays bound. No eligible selected link means wait. |
| `aggregate` | Selected eligible Wi-Fi and cellular connections transfer concurrently when available/range-capable. Require explicit cellular consent before acquiring/using extra cellular and enforce VPN policy below. No other transport is silently added. |
| Cellular consent absent/revoked | Do not request or transmit on cellular for explicit aggregation/failover. Cancel its workers and release request after quiescing. Continue on permitted Wi-Fi or wait. Consent concerns probes/DNS too, not just payload. System mode must also respect an application-level user choice to avoid cellular; when that choice cannot be established safely, wait rather than assume Wi-Fi. |
| Roaming/cost uncertainty | Initial policy: no automatic roaming opt-in. Fail closed for explicit cellular use if the app cannot establish allowed cost/roaming conditions using non-sensitive network capabilities. Prompt user for a scoped exception rather than requesting phone/location permissions. |
| VPN visible; no underlying-route consent | Use system/VPN mode only, or pause an explicitly selected aggregate job. Show why Wi-Fi+cellular aggregation is unavailable. |
| VPN + explicit underlying-route consent | User explicitly approves that selected Wi-Fi/cellular sockets can bypass VPN where OS allows; consent records policy version/scope. Reevaluate on VPN/network changes. This is not permission to bypass lockdown. |
| Always-on/lockdown/bind rejection | Respect OS refusal. No protected socket/unbound retries, VPN service, root command or settings change to circumvent it. Keep VPN-respecting mode or wait. |
| Wi-Fi/cellular unavailable | Use remaining selected permitted link only, with correct binding/counters; if none remain, checkpoint and wait. Switching from Wi-Fi-only to cellular requires preexisting cellular/failover consent. |

Persist preferences by logical transport policy, never blindly restore stale net handles. Kotlin owns a process-epoch/live-generation map of Network objects and capabilities; Go references validated logical IDs + generation. Every acquisition, resolver completion and route creation must match that epoch/generation. Reject UI-supplied handles, unknown/stale IDs and oversized malformed native snapshots. Native snapshot initialized-but-empty is different from not-yet-initialized.

Network acquisition is held only while authorized work needs it. Foreground notification/service and native NetworkRequest ownership live outside Activity/WebView; screen rotation must neither duplicate cellular requests nor release them while work continues. On idle/stop/revocation unregister callbacks and release unnecessary locks/requests after worker shutdown. Do not add wake/boot/network persistence beyond this lifecycle.

### 5.3 Target DNS, dial, failover and monitoring contracts

- Resolve hostnames on the selected Android Network using a small native resolver callback (or reviewed equivalent). Preserve current Network objects on Kotlin for API 26-27 instead of using Network.fromNetworkHandle unguarded. Android documents network-bound DNS and socket APIs in the [Network reference](https://developer.android.com/reference/android/net/Network). Native DNS callbacks execute off UI threads and outside Go/Kotlin lifecycle locks.
- Cross-language request shape: Resolve(requestId, networkId, generation, hostname); native completes with the same requestId/generation and validated IP literals or typed error. Go waits with context deadline and bounded in-flight requests; cancellation/late-generation replies are ignored and cannot resurrect a lost network. This is a proposed internal contract, not an existing exported function.
- Per-network DNS cache is bounded and generation-scoped. Validate resolved addresses at each dial/redirect, reject loopback/unspecified/link-local/metadata destinations, and require separate explicit per-job LAN policy for private ranges. Connect to a validated literal IP using that network's socket Control; retain original hostname for Host/SNI/certificate validation. No hardcoded public DNS/DoH/Cloudflare dependency is introduced.
- On loss/policy change stop new work on the generation, cancel and drain affected requests, invalidate DNS/cache/idle pools, release unfinished segment ownership and route remaining authorized work. Default first implementation may checkpoint/rebuild a runner's routes on change to preserve current engine design; it must not race an old worker writing the same range. Network reappearance triggers readiness/re-probe, not an independent hidden resume of user-paused jobs.
- Bound failover retries use existing bounded backoff concepts; network-specific failures can reroute, but TLS/credential/representation/policy/disk failures must not be disguised as a bad link or repeatedly retried on every network. The baseline's broad shouldDropRoute is insufficient; introduce typed failure classification.
- Re-probe through replacement routes and verify representation before assigning saved ranges. Cancel/drain worker and make durable checkpoint before a route-set rebuild. Preserve original URL credential origin even when current effective URL differs.
- Keep stable logical route counters for the process generation and per-job statistics. Aggregate Wi-Fi/cellular UI rates by summing current per-route job payload rates, timestamp samples monotonically, zero stale/idle/lost routes and separate retransmitted/discarded network bytes from written logical bytes if displayed. Existing counters are written payload; they are not cellular billing measurements. No public probe is needed to measure download speed.

## 6. Secure engine startup and shutdown

### 6.1 Proposed engine states and ownership

Engine states: `STOPPED -> INITIALIZING -> READY_BLOCKED -> RUNNING -> STOPPING -> STOPPED`. Initialization failure goes to `FAILED` with a native explanation and cleanup; it never starts the queue through an alternate backend. READY_BLOCKED means the API/UI can display state while jobs wait for network, service, credentials or consent. RUNNING indicates admission is permitted for eligible jobs, not that every queued job is active. One Engine instance per process owns manager/router/API/native resource registrations.

New lifecycle operations below are contract names, not existing generated APIs: Initialize, RegisterNativeResources, UpdateNetworkSnapshot, ConfirmReadiness, Stop. Keep gomobile-friendly primitive/string/interface payloads and version them; no framework or generated implementation is introduced now. Native listeners must be registered before events can be emitted, unlike the baseline ordering.

### 6.2 Initialization sequence

| Step | Owner / ordering requirement | Failure behavior |
| --- | --- | --- |
| 1 | Kotlin Engine single-flight initialization validates app-private roots, supported secure WebView bootstrap features and native adapter availability. Readiness is closed. | Display a native blocking error; no background download or mock mode. |
| 2 | Prepare Keystore state reader and live Network map/observer. Native may observe connectivity now but must not request extra cellular before applicable consent/work demand. | Distinguish no networks from initialization failure; no implicit link enumeration fallback. |
| 3 | Go Initialize constructs manager without scheduling, validates/decrypts/migrates state and reconciles private files. Register listener/native callbacks before manager events. | Preserve last valid snapshot/partials and expose typed recovery failure; do not auto-reset corrupt state or plaintext-fallback. |
| 4 | Generate at least 32 cryptographically random bytes as per-process capability; allocate `127.0.0.1:0`, derive exact origin, validate embedded assets and install mandatory-auth handler. | Randomness/bind/asset failure cancels initialization and closes every acquired resource. No auth-disabled continuation. |
| 5 | Kotlin loads bundled UI at that exact origin, configures origin/main-frame-verified native messaging and obtains sanitized state. Process capability never enters URL/cookie/durable state. | Unsupported listener/origin/bootstrap produces actionable error and denies native authority. |
| 6 | Supply initialized network snapshot/generation and validated persisted user policy. For runnable work, perform eligible user-driven foreground-service start, confirm its preparing notification and then acquire consented cellular request as needed. | Start denial or network timeout leaves jobs waiting; do not run then retroactively try to acquire foreground protection. |
| 7 | Native confirms readiness for a specific epoch/policy/network generation; manager schedules only eligible desiredRun jobs. Before each runner/probe/dial it rechecks current policy. | Policy/network changes close admission for affected work immediately; no startup race unbound download. |

The order deliberately splits current mobile.Start/service.Attach/Manager.Start into preparation and scheduling. SetLinks completion alone is insufficient because service readiness, user consent and persisted path/credential validation also gate scheduling. An initialized empty network list is a valid READY_BLOCKED condition. Repeated Activity creation calls attach to existing Engine; they never duplicate manager loops, observers, requestNetwork callbacks or API servers.

### 6.3 UI detach, background and explicit stop

Activity/WebView detach only cancels its event stream and clears JS capability references/native page bindings. It does not call global Stop or cancel active jobs. DownloadService remains visible while work continues. Recreated UI obtains the same live process endpoint/capability through the verified native path; a new process gets a new capability/epoch, making old streams/requests invalid.

Full Stop and service timeout are separate from UI detach:

1. Atomically enter STOPPING, close scheduler/new-job admission, mark transfer intent for permitted future recovery and reject new work-producing API/native operations. Existing UI may receive a sanitized stopping notice.
2. Cancel all workers/probes/DNS/export operations that cannot safely outlive stop, without holding manager/native locks while waiting. Drain to a **single overall shutdown deadline**, not baseline's per-runner timeout multiplied by runner count.
3. Flush safe file data and commit a final authenticated snapshot from stopped worker state. Surface persistence failures natively; never acknowledge durable pause/stop/completion if its checkpoint failed. If deadline expires, retain previous known-good checkpoint and treat later launch as crash recovery, not clean shutdown.
4. Close event clients/listener/HTTP server, revoke capability, cancel service contexts, close direct transport connections, invalidate DNS/generations and release retained file descriptors. Order cancellation and bounded drain so no callback writes into a disposed instance.
5. Unregister connectivity observation and cellular requests, release CPU/Wi-Fi locks and stop foreground notification/service when no authorized job/export needs them. Clear callbacks/maps/secret buffers and mark STOPPED. Repeated Stop is idempotent; subsequent Initialize cannot overlap old writers.

Kotlin must implement a short, bounded timeout path compatible with the system callback; it cannot block main/UI thread doing an unbounded Go Shutdown. Background-service time limits/start restrictions remain platform constraints, not bugs to bypass with boot receivers or persistent restart loops. The current dataSync timeout handler is at `DownloadService.kt:102-108`; official [foreground-service timeout guidance](https://developer.android.com/develop/background-work/services/fgs/timeout) limits the time available for service cleanup. Force-stop requires user-permitted relaunch; no guarantee of uninterrupted downloading through force-stop/reboot is made.

## 7. Authenticated local API and native communication contracts

### 7.1 HTTP transport and authorization

Retain `internal/httpapi` with Go net/http; the API is an **in-process Android control plane**, not a standalone or remotely accessible service. Keep plain HTTP only for loopback, scoped by `android/app/src/main/res/xml/network_security_config.xml`; remote download TLS is a separate Go transport policy.

| Surface | Target contract |
| --- | --- |
| Exact origin | `http://127.0.0.1:<allocated-port>`, derived natively after bind. No localhost aliases, wildcard hosts, arbitrary ports, IPv6/all-interface listeners or externally supplied launch URL. Validate Host/port on every request. |
| Bundled assets | GET/HEAD for an explicit dist asset set may be public to bootstrap, but contain no tokens/dynamic private state, expose no engine files and deny directory listing/unexpected methods. Public assets grant no RPC/native authority. |
| Protected endpoints | `GET /api/ping`, `GET /api/events`, `POST /api/call/{method}` all require valid Bearer capability; ping returns only API version/kind/process epoch, not secrets. Remove `/api/file/{id}` and arbitrary server file streaming. |
| Capability | At least 256 random bits, scoped to process and current engine instance; constant-time compare; never accept empty/query/cookie/Basic auth. Never log/store/echo Authorization. Stop/restart revokes. |
| Browser origin | Validate exact Origin for POST; reject null/foreign/ambiguous origin and cross-site Fetch Metadata. Valid GETs that omit Origin can be accepted only with Bearer + exact Host and no contradictory browser metadata. Origin/Host is defense in depth, never identity: native processes can forge headers. |
| Cross-origin | No CORS grants, no cross-origin API preflight approval, no redirects from protected endpoints. No referer/token URL fallback. |
| Version | Preserve current route/method names where retained, add explicit API schema version 1 handshake. Version mismatch fails visibly; no fallback to server/desktop/mock. Do not assume HTTP success means unknown fields are supported. |
| Request framing | Retain JSON argument arrays to minimize API.ts/dispatch churn. Require exact arity/types per method and bounded field lengths; reject unknown security-sensitive fields and obsolete proxy/Dir/raw-header fields. Content-Type application/json for RPC. |
| Response framing | Keep `{result: ...}` success for retained methods. Structured sanitized `{error:{code,message,retryable}}` with non-2xx status for validation/auth/conflict/readiness failures; update API.ts accordingly. No raw Go URL/network error that contains credentials. |
| Concurrency | Bound in-flight RPC/probe/import/DNS requests and event clients; UI debounce is not an abuse control. Overload rejects predictably and does not spawn unbounded goroutines. |

Initial size defaults follow existing limits where defensible: at most 16 MiB RPC body (`httpapi.go:55`) and 10,000 batch/import items (`internal/batch/batch.go:21`), applied uniformly to JSON/CSV/text and native-share input. Reject oversized imports rather than silently accept a truncated parse. Header/URL/text bounds must be explicit implementation constants with boundary tests; native commands cannot use the 16 MiB import allowance as permission for arbitrary large message payloads. ProbeMany retains at most eight active probe workers per batch (`service.go:206-223`) but also needs a global limit across simultaneous batches. All cap choices are security requirements, not currently validated resource guarantees.

### 7.2 Retained method contract

Schemas below are targets derived from current dispatch `httpapi.go:144-299` and frontend use; no endpoints are implemented/removed in Phase 1. Each accepted mutation is serialized through engine ownership, returns sanitized result and defines durable versus pending acknowledgement.

| Method group | Inputs / result / authority |
| --- | --- |
| Kind, AppInfo, GetState | Android kind/API version/local app version/attribution and sanitized JobView/SettingsView/NetworkView/engine state. Never private filesystem roots, raw URLs/query tokens, auth headers, native handles, proxy secrets or Keystore material. GetState includes processEpoch/stateRevision for event resync. |
| AddDownload | One typed request: clientRequestId, original URL, display filename hint, bounded connections, initial paused intent, logical routePolicyId, optional secret credentialRef, approved HTTP/LAN policy scope. No Dir/proxy/raw network handle. Result identifies durable accepted job. URL/credentials are write-only in this channel. |
| CreateBatch | One bounded list of typed items + name/concurrency/sequential flags, no per-item filesystem root overrides. Return accepted/rejected item indices and sanitized reasons, rather than silent skipping; persist accepted transaction and deduplicate clientRequestId. |
| Probe, ProbeMany | Authorized URL(s), credentialRef/policy IDs and session ID; same request/network policy as workers. Return size/range support/filename/category/redacted display origin, no secret FinalURL. Cancel obsolete sessions and reject unbounded simultaneous probes. |
| ExtractURLs, ExpandPattern, ParseImport | Bounded text/content; normalize/validate HTTP(S), return entries for user confirmation, not automatic network/file actions. Ignore/reject obsolete imported Dir/proxy fields explicitly; do not promote them to trusted authority. |
| Pause, Resume | Job ID list; return pending/committed transition and reasons. Pause sets user desiredRun=false. Resume validates policy/readiness and may produce queued waiting state; it is not permission for undisclosed cellular/VPN routing. |
| Remove | Job IDs plus explicit managed-file deletion intent; wait/cancel safely; never arbitrary paths. Exported user-owned URI deletion requires separate native user-mediated policy. |
| RetryFailed, UpdateBatch, SetSpeedLimit | Logical job/batch IDs, bounded parallel/sequential/display settings and nonnegative rate; no hidden restart of consent/credential-blocked jobs. |
| UpdateSettings | Validated patch/typed object containing only exposed Android settings. Preserve MaxActive/default connection/speed options, notification/theme, logical route preferences and explicit consent transaction reference. Never let writing a boolean simulate native consent or supply private roots/handles. |
| ListLinks | Logical IDs/generations, transport type, eligibility, label, reason and current speed. Keep raw IP/interface detail native unless explicitly necessary; no device identifiers. |
| PendingURLs | Drain acknowledged native-share entries by ID; integrate at Android bootstrap as well as external:urls events. Bound queue/deduplicate and avoid exposing shared secret URLs to unauthenticated clients. Retain user confirmation before submit/probe. |
| DiskFree | If retained, no user path argument: native-managed storage summary only, including staging/export space needs. |
| CheckLinks | Passive current capability/eligibility status only, or remove method and use ListLinks. Opening Network UI must not send public diagnostic requests. |
| ChooseDirectory | Remove arbitrary text directory editing RPC; native export destination picker supersedes it. |

Drop CheckUpdate/InstallUpdate/XrayAvailable/ParseProxies/FetchSubscription/TestProxy and all aliases/unknown calls; no generic reflection dispatch. Generic manual auth headers from baseline must be transformed into scoped native/backend credential input, not freely stored/returned Job.Headers.

### 7.3 Event stream and synchronization

Retain SSE over `GET /api/events`, but use fetch streaming with Authorization rather than cookie-dependent EventSource (`api.ts:148-161`). Implement bounded UTF-8/SSE parsing, cancellation on detach, bounded exponential reconnect and GetState resync. Do not append a token to the SSE URL to retain EventSource.

Event envelope: `{epoch, sequence, stateRevision, name, data}`. Data is the same sanitized DTO model as GetState; retain job, progress, jobs:removed, batch, batch:removed, settings, links, job:done and external:urls semantics. Remove browser/clipboard/updater events. Add lifecycle/blocked/export notices as typed extensions. Store and UI must tolerate progress coalescing, duplicate/reordered/disconnected delivery: sequence/epoch gaps trigger resync, job completion is applied idempotently and no replayed event repeats file export/open.

Define a single state revision for mutations and snapshot, with ordering around snapshot+subscription. Subscribe and buffer bounded events, acquire GetState at revision R, then apply events newer than R; if buffer overflows or epoch changes, resync. Do not rely on the baseline's resync-then-listener-registration order to be race-free. Progress is advisory/coalescible; state snapshots/acknowledged mutation results are authoritative, and durable checkpoint acknowledgements have their own revision.

### 7.4 Native messaging and gomobile boundary

Two distinct channels exist: WebView-to-Kotlin user commands (untrusted until validated) and Kotlin-to-Go internal callbacks (trusted native resource decisions, still schema-validated). Do not expose resolver/Keystore/network handles through JavaScript.

Native WebView message envelope: `{version:1, requestId, type, payload}`. Exact-origin listener requires sourceOrigin==runtime origin and isMainFrame=true for every request. Allow only bootstrap/get-capability, open completed job, export completed job, show owned downloads and user consent/picker requests. Strict type/length checks; results correlate by requestId; unknown types fail. Source/port/page epoch changes invalidate listener replies. Bootstrap returns capability only to the verified top-level document, held in JS memory; do not include it in HTML, native logs, exception text or Android saved instance state.

Open/export take job IDs; Kotlin rechecks state/owned file with Go and uses native confirmation/picker where an external grant/cost/privacy action requires it. A JS-supplied `userGesture=true` is not proof of consent. Read grants are per completed URI only. Package-install MIME/APK Open never launches an installer; explicit export may save inert APK bytes. Incoming Android ACTION_SEND text is an untrusted queued draft, never engine configuration/URL auto-execution.

Internal native/Go contracts use process epoch + request IDs/generations with primitive/gomobile-friendly serialized data. Kotlin retains keys/Network/content URI grants; Go owns queue/partial/credential-reference state. Callbacks post UI/service work appropriately, use worker threads for DNS/encryption/export and avoid cross-language calls under engine/router locks. No native arbitrary shell command, arbitrary path, raw socket handle import, install-source settings intent or unrestricted URL bridge is allowed.

CSP/navigation contract: default-src 'self', connect-src 'self', frame-src 'none', object-src 'none', base-uri 'none', frame-ancestors 'none'; no remote scripts/fonts/frames or script-evaluation exception for untrusted data. Adapt only style directives to actual Svelte output; do not allow unsafe script execution to fix a build. Disable file/content access and release debugging, keep SSL errors fatal, deny unexpected schemes, prevent service-worker storage of capabilities, and open explicit approved external HTTP(S) help links outside the privileged WebView.

## 8. Secure storage, recovery, export and credential contracts

### 8.1 Private path model

Proposed managed layout under app filesDir (names are contract examples, not created directories):

```text
files/fluxlink/
  metadata/                 encrypted snapshots / generation manifest
  staging/<job-id>.part      seekable private partials; never FileProvider-shared
  completed/<job-id>.data    immutable completed bytes; narrow provider root
  recovery/                 private reconciliation records; no plaintext secrets
```

Display filename is metadata, not storage identity. Job IDs are randomly generated by backend; all filesystem operations derive paths from validated owned IDs under fixed native roots. Raw Dir from RPC/import/settings is rejected. Avoid directory symlink traversal and TOCTOU: use root-relative/no-follow operations, exclusive partial reservation and atomic no-clobber finalization. Validate regular-file identity/ownership and exact size/segment bounds on resume/delete, not just string-prefix canonical paths. A private directory reduces exposure but does not justify unsafe resume-state inputs.

Keep current Go seekable WriteAt/Truncate engine behavior (`runner.go:125,148,366,427`); SAF/content URIs cannot be assumed seekable and are never passed to Go as filenames. Native export consumes read-only completed bytes through a validated job operation, not a UI-provided private path. Disk space checks account for preallocation and duplicate staging/export space; disk full produces recoverable state and truthful notice, not deletion of another file to make room.

FileProvider root is completed/ only, non-exported, individual read-only grants; metadata/staging/recovery/root '.' entries are forbidden (`res/xml/file_paths.xml` is currently broader). For exported files, prefer their owned MediaStore/SAF URI directly. Completion notification and explicit Open use the same validated path/URI policy and package-install restriction.

### 8.2 Durable state and recovery

Persist schemaVersion, epoch-independent stable job IDs, original protected source/credential refs, user desiredRun/policy/consent versions, validator/representation identity, logical filename, partial identity, disjoint segment ranges and durable done counts, transfer/export status and checkpoint revision. Do not persist live Network objects/handles, process capability or transient transport sockets. System-created epoch changes on every engine restart.

Durable checkpoint ordering is a required improvement over the current once-per-second plaintext snapshot: capture consistent worker range progress; flush corresponding file bytes; advance durable done counts only for flushed data; authenticate/encrypt complete metadata snapshot and atomically replace with known-good fallback/reconciliation record. Foreground progress may lead the durable checkpoint, but UI must not label it safely recovered until committed. Avoid fsync on every chunk; retain batching and measure overhead later. Do not call native crypto while holding scheduler locks or on Android UI thread.

On cold recovery: open/decrypt/authenticate snapshot; validate schema/resources; map only owned managed files; verify no overlapping/out-of-bounds ranges and file identity/length; rebuild live policies/networks; reauthorize secrets; re-probe remote original URL; validate size/range support and strong representation identity before reusing bytes. Baseline only checks certain size/ETag mismatches; target must handle missing/weak/changing validators and cross-route inconsistency. Conservatively restart unprovable ranges rather than trust preallocated zeros or combine two representations. Stream mode without reliable ranges restarts from zero and makes that visible.

Finalization is a recoverable transaction: drain workers -> flush file -> write durable intent -> no-clobber move within managed storage -> commit completed snapshot. Reconcile a crash between move and snapshot by file identity and transaction generation; never blindly delete orphan-looking bytes or mark a renamed partial complete without checks. Completion does not imply a malware scan/digest verification. A controlled expected digest can verify transfer tests; optional future user digest is a separate feature decision.

Migration of upstream JSON occurs only after validation, with the queue blocked: keep valid URL/name/range intent, remove obsolete proxy/subscription/automatic cookie state, reject arbitrary old Dir and ask the user before importing legacy public partials into private storage. No automatic broad copy/delete of public files. Invalid/corrupt/encryption-key-lost state surfaces recovery mode and preserves existing bytes; there is no silent rename-and-empty reset. Migration backups containing secrets must be encrypted/private with explicit bounded retention. Removing a feature must not silently drop unrelated jobs.

### 8.3 Credential policy and persistence adapter

Remove browser/native-messaging cookie harvesting, proxy credentials/subscriptions and session-bearing process arguments. Retain optional user-entered HTTP authentication only as origin-bound secrets, memory-only by default. Store a credentialRef plus original canonical origin; normalized scheme/host/effective port scopes authority. Do not allow arbitrary Host/Proxy-Authorization/hop-by-hop or malformed headers. Only a small reviewed allowlist of non-sensitive headers may cross origins; Cookie/Authorization/custom secret fields must never follow cross-origin redirects or newly constructed FinalURL requests automatically. Reject HTTPS downgrade regardless of retries/ranges/probes.

Original URLs can contain signed-query tokens and are required for recovery, so encrypt necessary durable URL metadata too. Clear editable frontend secret fields after submission; sanitized UI state displays redacted origin/filename, not credentials/full signed queries/FinalURL. Redact HTTP/native errors, debug logs, toast details, progress and exports of configuration. Memory-only credentials are lost on process death by design; resume waits for re-entry. Remembered credentials require explicit user choice.

Kotlin Keystore owns a non-exported AES-GCM key; a narrow native adapter encrypts/decrypts private snapshots/optional secrets with unique nonce per write and authenticated schema/app-purpose data. Go receives only necessary decrypted engine state in memory, never the key. Private files store version/nonce/ciphertext/authentication metadata. Keystore availability/tamper/key invalidation failures block protected operations with a native recovery path, never plaintext fallback or automatic key regeneration that makes old state disappear silently. Use a key configuration compatible with permitted background recovery (no surprise per-chunk UI prompt); device locked/OS-unavailable cases still wait safely. No new cryptographic framework is needed.

Snapshot persistence must return errors to Manager/native lifecycle and durable RPC acknowledgements; current persist's ignored Save error must be removed in a later implementation phase. Atomic encrypted file replacement must be tested under process death, truncated writes and missing keys. Temp/backup files receive the same privacy and retention as live metadata.

### 8.4 Native file export

Export state is independent: `not_exported -> awaiting_destination -> exporting -> exported`, with typed retryable error/cancel states. Preserve completed private file on any failure. Initial scope is explicit user export; automatic export policy would require a separately consented destination and the same recovery rules.

Use MediaStore.Downloads for owned entries on API 29+, with pending/incomplete publication handling; use SAF document creation on API 26+ as the common/legacy path. Android documents user-mediated URI access without broad storage permissions in its [SAF guide](https://developer.android.com/training/data-storage/shared/documents-files). Only approved content destinations/providers and persistable grants where applicable are retained; grant revocation/collision/disk-full/cancel/crash are retryable export conditions. Do not request storage/phone/location/all-files permissions to emulate raw-path export.

Export reads immutable completed bytes, writes only the selected/new owned URI, verifies bytes copied and commits export record before success notice. API 29+ pending entry is published only after successful close/validation. SAF providers may not support rename/seek/atomic publication; acknowledge that limit, keep the private completed copy and identify/clean only FluxLink-created incomplete output when safe. Never overwrite an existing user document silently; choose create-new collision behavior. Expose transfer-complete versus exported status honestly; exported files remain user-owned after app uninstall, private originals do not.

On export crash, reconcile durable export intent/URI and owned target before retry; do not automatically create endless duplicates or delete an unrelated URI. Partial visibility limits of a chosen provider must be described. Remove exported documents only through an explicit native user operation and valid ownership/grants; Remove download history is not permission to erase arbitrary exported files.

## 9. Security boundaries and finding disposition

| Trust boundary | Required enforcement and reason from current source |
| --- | --- |
| Other apps/processes -> loopback | Loopback is shared host networking, not an app sandbox. Require capability + exact host/origin policy for all control/events; no server mode. Baseline permits cookie/query auth and disabled auth depending on Config (`httpapi.go:81-108`). |
| Bundled UI -> native | Exact origin + main frame + typed allowlist, native revalidation/consent. Current host-only navigation (`MainActivity.kt:117`) and global JavascriptInterface cannot make this guarantee. |
| Native network state -> engine | Native-only generation/handle mapping, initialized snapshot, policy/readiness barrier and cancellable DNS; JS never supplies OS authority. Current SetLinks JSON merely replaces a list. |
| Remote origin -> request secrets | Consistent scoped headers on every request, TLS validation and redirect/dial destination policy. Current FinalURL range requests reconstruct original headers (`runner.go:320-334`). |
| Remote responses -> engine/file | Bounded parsing/requests, Content-Range/length/representation checks, validators, limits and safe filename metadata. Remote server never selects storage root or installed executable. |
| Disk/state -> recovery | Authenticated versioned state, managed path/file identity checks and durable ordering; do not trust old Dir/segment metadata just because JSON parses. |
| Engine -> UI/events | Redacted DTOs/revisions, not Manager.Snapshot private structs; current GetState returns Snapshot directly (`service.go:178`). |
| Engine -> file export/provider | Immutable completed job IDs only, narrow read grant and user-selected destination, no installer action. Current FileProvider roots and raw paths are too broad. |
| Dependency/build input -> developer/release | Patched verified pins, runtime/tool graph and licence review, Windows-only tooling and fail-closed release signing; no build or package resolution approved by this document. |

F01-F13 remain **open, not implemented/tested**. Architecture covers them as follows: F01 in request/probe/worker origin policy; F02 in dependency graph gates; F03 in retained local API versus removed standalone server; F04 via updater elimination; F05 via exact-origin capability/WebView/events; F06 via consent/network/DNS/VPN policy; F07 via DTO/Keystore/durable state; F08 via future explicit release signer; F09 via verified Windows build chain; F10 via managed files/checkpoint/export; F11 via provider/native URI confinement; F12 via no unsolicited probes/updates and passive speed measurement; F13 via HTTPS policy with narrow loopback exception. A source-only contract cannot close a finding.

Required Android permissions remain those identified in the approved plan: network access/state, CHANGE_NETWORK_STATE for cellular requests, necessary Wi-Fi/CPU lock permissions, foreground dataSync service and notification permissions. Remove REQUEST_INSTALL_PACKAGES with installer path. Remove WRITE_EXTERNAL_STORAGE/requestLegacyExternalStorage only when private staging/native export replaces legacy writes, including API 26-28. Retain allowBackup=false/non-exported service/provider. Review merged manifest later; no new framework/permission is authorized simply to make tests pass.

## 10. Precise Phase 2 removal boundaries

Phase 2 is authorized and source changes are recorded in the phase reports. The table defines the full boundary; desktop, standalone-server and development-simulator rows were implemented in Phase 2C. Preserve upstream baseline/history/notices and the separate read-only source snapshot. Do not place archived Go packages under normal active module discovery.

| Feature | Phase 2 source boundary and consumer cut | Must retain / work deferred |
| --- | --- | --- |
| Standalone server | Remove/exclude active `server.go`, server/container build targets and deployment configurations (Dockerfile, docker-compose.yml, `build/docker/desktop.Dockerfile`, relevant Makefile/workflow branches). Remove server frontend backend selection/remote-password configuration. | **Keep internal/httpapi, Hub, mobile listener, Android RPC/events and embedded assets.** Basic Auth/server Config cleanup must not remove current Android token auth before its replacement; mandatory bearer hardening finishes in Phase 5. |
| Upstream updater | Cut service updateLoop/CheckUpdate/InstallUpdate/SetShell updater fields/event types; mobile updates path/Installer/OnInstallUpdate; `internal/update/`; frontend API/store/release notices/Settings actions/types/mocks and upstream download triggers. | Keep local version/Android AppInfo/attribution using `internal/version` with no update network call. Patch listeners/generated binding consumers together later; no stale callable installer. |
| APK install | Remove Kotlin Engine installer/unknown-sources settings intents, install-source permission and associated strings/listener; remove install RPC/native bridge exposure. Restrict generic Open/notification MIME path too. | Keep inert arbitrary downloads, explicit export, ordinary non-install completed-file Open and completion notifications. Provider narrowing awaits storage migration if needed. |
| Browser extension/cookie acquisition | Cut `browser-extension/`, `internal/browser/`, `build/linux/native-messaging/`, registration/native-message/CLI parsing; BrowserSetup and ExternalDownload/PendingDownloads/fromBrowser/incoming queue/cookie-prefill consumers; package-extension script/jobs. | Keep Android ACTION_SEND/OpenURLs/external:urls/PendingURLs, user paste, import/batch parsing. Manual credentials are a separate explicit scoped secret path; do not equate generic header support with cookie harvesting. |
| Desktop | Remove active root `main.go`, `app.go`, `internal/autostart/`, Wails config/runtime consumers and platform install/assets/workflow targets not required by Android. Refactor service's OpenFile/ShowInFolder/URLArgs/Desktop AppInfo/clipboard events. | Keep all six necessary Kotlin shells, Svelte UI, Go engine. Extract Android-needed DiskFree support or route it natively BEFORE removing `internal/platform`; no xdg-open/Windows registry/desktop launcher in runtime. Do not delete shared app icons/fonts/notices merely because path starts build/. |
| Xray/proxy feature surface | Phase 3A extracted direct HTTP construction; Phase 3B/3C removed proxy/Xray Go source, RPC/service consumers and proxy UI/state paths. | Network-specific DNS and routing/failover policy remain deferred. Dependency manifests were not pruned; no F02/security closure or runtime validation is claimed. |
| Proxy frontend | Phase 3B/3C removed proxy selectors, subscription/test tab and matching API/types/store branches. | Connections, MultiLink settings/OnMultiLinkChanged bridge, logical link selection and per-network rates/segment labels remain. Opening Network only refreshes local link state; it no longer triggers connectivity probes. |
| Dev desktop simulator/mock fallback | Exclude `cmd/android-sim` from product/runtime; remove automatic createMockBackend/Wails/server detection in production API client and desktop-only App handlers/onboarding. | Keep test-only fixtures outside production entry and real queue UI. Android bootstrap failure is visible, not fake success. |
| Obsolete state/settings | Phase 3B/3C removes proxy settings and detects legacy proxy-routed jobs on load, pausing unfinished jobs with a warning instead of silently resuming over direct transport. | Subsequent saves omit removed proxy fields; no user-state migration was executed during source work. Broader versioned migration for remaining legacy settings and protected state remains Phase 4. Preserve valid jobs/segments and unrelated user intent. |
| Scripts/workflows/dependencies | Remove/exclude unused active platform packaging targets after consumers are removed; keep provenance snapshot. Inventory manifests/import graph. | No automatic installs/builds during removal without authorization. Full pin/prune/lock regeneration/Windows CI/toolchain verification is Phase 6; no blind go.sum deletion or @latest tool install. |

Phase 2 must not accidentally implement all later phases under the label simplification. Small prerequisite interface extraction is allowed only within its explicit authorization and must preserve required runtime paths; major network/DNS/storage/bearer-auth rewrites stay in Phases 3-5. Phase 2C preserves the current Android token/query-cookie authentication; Phase 5 owns its replacement. Do not claim code/dependency removal unless caller/import/artifact evidence supports it.

Expected Phase 2 evidence: focused changed-file set, removed-feature caller/callee matrix, retained Android reachability map, unchanged baseline/licences, explicit remaining dependency/runtime exposure, and updated progress/finding state. Compile/runtime validation is separate and only runs if authorized; this architecture does not grant that permission.

## 11. Implementation acceptance criteria and verification status

### 11.1 Phase 1 documentation acceptance

| Criterion | Phase 1 evidence / status |
| --- | --- |
| Original development documentation preserved first | Local commit `a2e93844546939c6ca6d02baba7ea1691a71af4a` contains exactly AGENTS.md, DEVELOPMENT_PROGRESS.md, SECURITY_AUDIT.md and SECURITY_REMEDIATION_PLAN.md. No push. |
| Current architecture and dependencies traced | Sections 1, 3-5 cite actual manager/runner/mobile/native/frontend paths and distinguish implementation gaps from intended behavior. |
| Mandatory capabilities retained in design | Go engine, Kotlin/Svelte, dual-network acquisition/binding, adaptive segments, parallel jobs, per-route counters, recovery and background service explicitly retained. |
| Startup/shutdown defined | Section 6 defines owners, states, readiness, rollback, global deadline, cleanup and Activity independence. |
| Local API/native contracts defined | Section 7 defines retained endpoints/methods, bearer/bootstrap/DTO/event/version/consent boundaries and no standalone server. |
| Network/storage/credential contracts defined | Sections 5 and 8 define selection/cellular/VPN/failover/DNS, private seekable files, recovery, export and protected secrets. |
| Phase 2 boundaries precise | Section 10 identifies feature roots, consumers, retained dependencies and deferred prerequisites, including direct transport extraction before proxy deletion. |
| Source/licences/dependencies/builds untouched | Required final Git/file checks against upstream and preservation commit; record actual outcome in DEVELOPMENT_PROGRESS.md, not assumed from this table. |

### 11.2 Downstream implementation gates (all unrun)

| Gate | Required observable outcome | Plan tests |
| --- | --- | --- |
| Runtime/tool dependency reduction | No removed-feature graph/artifact paths; retained graphs patched/triaged and notices preserved. No dependency is cleared on assumption. | T01, T13, T14 |
| Request security | Scoped secrets on all probe/redirect/new FinalURL/range/stream/retry paths, strict certificate validation and no HTTPS downgrade, user-scoped HTTP/LAN exceptions only. | T02 |
| API/WebView authority | Only bound ephemeral loopback, mandatory non-empty capability, other ports/frames/apps/stale tokens denied, no filesystem/installer/server escape; event/bootstrap recovery succeeds. | T03, T05 |
| Startup/stop readiness | No job/restore/probe before native network/service/policy readiness; initializer failure closes all resources; timeout/cancel does not leak workers/requests/locks; UI detach retains foreground work. | T05, T08 |
| Real multi-network operation | On a permitted physical dual-network device, both Wi-Fi/cellular carry payload concurrently for suitable ranged files, correct binding and DNS, adaptive work stealing, parallel jobs and coherent per-link counters; digest equals fixture. No emulator-only claim. | T06, T07 |
| Policy/failover | Selected single link stays bound; missing/changed network/VPN/consent closes affected routes and resumes only authorized unfinished ranges. No fallback/default/proxy leak or lockdown bypass. | T07, T08 |
| File/state correctness | No traversal/overwrite/delete races outside owned roots; worker/checkpoint/fsync ordering survives interruption; corrupt/key-lost state blocks safely; authenticated persisted secrets and redacted UI/logs verified. | T08, T09, T10 |
| Export/provider | Completed bytes export on API 26+ without broad storage permissions; incomplete outputs/collisions/revoked grants handled; no state/staging grant and no APK installer action. | T11, T14 |
| Privacy | No automatic update/public probe/subscription/remote asset traffic at startup/idle/panel opening; actual job/network telemetry remains local. | T04 |
| Windows and release identity | Verified Windows-native tools/gradlew.bat, native bind/ABIs present, final manifest checked and release signer required; no Ubuntu/WSL/Docker/Bash or debug fallback. | T12 |

No T01-T14 scenario, compiler, package manager, script, application, generated binding or APK has been executed to establish this document. Documentation/source inspection checks do not establish throughput, background reliability, DNS route correctness, tamper resistance or installation safety. Numeric limits, API payload syntax, platform WebView support and native crypto/export implementation details require the specified implementation tests before release.

Implementation handoff: update contracts explicitly when source constraints require a change, preserving mandatory capabilities and reporting tradeoffs. Phase 1 was documentation-only; Phases 2A-2C source work and limits are recorded separately. **Stop at the Phase 2C boundary and wait for explicit Phase 2D authorization.**
