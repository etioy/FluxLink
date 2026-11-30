# FluxLink development instructions

## Project and scope

FluxLink is an Android-only multi-network download manager based on Advance Download Manager. Follow `local-development/SECURITY_REMEDIATION_PLAN.md` and use `local-development/SECURITY_AUDIT.md` as historical evidence. Phase 3B/3C proxy/Xray source removal is complete at static-review level. User instructions define the active milestone; do not start a later phase without authorization.

Work in focused, implementation-first milestones. Inspect callers and relevant tests before editing, preserve existing patterns, and avoid unrelated refactors. Do not create a new phase report or intermediate checkpoint unless requested. Keep `local-development/DEVELOPMENT_PROGRESS.md` concise and current. Store local phase reports in the same Git-ignored folder.

## Platform and change control

- Use Windows, PowerShell and VS Code only. Do not use Ubuntu, WSL, Docker, Linux containers or Bash build orchestration.
- Do not install tools/dependencies, alter manifests/lock files, run builds/tests/application scripts, generate AAR/APK artifacts or install apps unless explicitly authorized for the current milestone.
- Do not push, publish artifacts, trigger releases or modify remote GitHub state without explicit authorization.
- Preserve the upstream baseline commit `6da777d970e97945d71a39711c5dc85c108a0095`, immutable tag `upstream-baseline-v0.2.0`, canonical source snapshot, Git history, `LICENSE`, security reference documents and all applicable third-party/licence notices.
- Never overwrite unrelated user changes or inspect unrelated personal files/credentials. Do not inspect or alter actual user runtime data during development. Any application compatibility path must be narrow, preserve state and intent, and never silently change a job's route/privacy behavior.
- Keep original application identity and attribution. Do not redesign or rebrand.

## Required Android behavior

Retain the existing Go download engine and Kotlin/Svelte application. Preserve segmented and parallel downloads, dynamic work stealing, pause/resume/recovery, batching, Wi-Fi/cellular acquisition, network-specific socket binding, per-network throughput statistics, background service/notifications, native sharing, user-entered URL/paste, authenticated loopback RPC/SSE and native file opening with its APK guard.

`server.go` was a standalone application; it is distinct from Android's embedded authenticated `internal/httpapi` API. Keep `internal/httpapi`, `mobile/mobile.go`, Android RPC/SSE, `ACTION_SEND`/OpenURLs/PendingURLs/`external:urls` and embedded frontend assets.

## Security invariants

- Keep Android loopback authentication fail-closed. Do not weaken existing auth before its approved secure replacement. Do not add public listeners, permissive CORS or unauthenticated RPC/SSE.
- Use `internal/nettransport` for direct HTTP. Preserve TLS certificate/hostname validation, `links.Control` and Android NDK socket binding. Do not add environment/system proxy fallback or silent unbound retries. Network-specific DNS, route generations/failover, cellular consent and VPN policy remain unimplemented until separately authorized.
- Treat URLs, headers, cookies, persisted state, paths and network handles as untrusted. Do not log/expose secrets, follow credential-bearing redirects across origins, or broaden filesystem/provider access.
- Do not add broad Android permissions or bypass VPN/lockdown/OS consent. External requests must be tied to user intent; no mock success or silent backend fallback.
- Keep findings F01-F13 open until the remediation plan's required evidence is complete. Static source removal alone is not security/runtime validation.
- Preserve download recovery and unrelated job state; do not silently reset, discard or overwrite user data.

## Validation and reporting

Run only checks authorized by the current task. Prefer narrow static/reference/interface checks when compilation is prohibited. Report exactly what was checked, what was not run and known blockers; do not claim runtime behavior from source inspection. Physical-device testing is required for actual Wi-Fi/cellular routing, VPN behavior and background operation.
