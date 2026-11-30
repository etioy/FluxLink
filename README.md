# FluxLink

FluxLink is an Android-only multi-network download manager developed by @etioy. It has its own launcher icon, branding and redesigned Android interface.

The Go download engine comes from [Advance Download Manager](https://github.com/StrStark/advance-download-manager) and has been extended for FluxLink. The fork also adapts upstream Android and Svelte components, including the add-download and batch workflows. Interface icons use Lucide.

## What FluxLink does

- Runs segmented and parallel downloads with pause, resume and recovery. Add links individually, in batches or through Android’s share sheet.
- Supports Wi-Fi only, mobile data only, automatic routing and combined Wi-Fi + mobile data. Eligible routes use Android network-specific DNS and socket binding. The scheduler can give a late or recovered route work within the global and per-host connection limits.
- Shows measured speed, progress and active connections in Dashboard, Downloads and Network. Advanced diagnostics distinguish allocated workers, established connections and connections recently carrying data.
- Uses an Android foreground service for background downloads. The notification shade shows speed and progress with **Pause all** and **Open FluxLink** actions. Completion notifications offer **Open file** for supported files.
- Stages unfinished files privately. Completed files are exported to **Downloads / FluxLink** by default or to a folder selected through Android’s document picker.
- Offers light, dark and system themes. Network changes show **Applying…** followed by **Applied** after the save succeeds.

Starting with build 14, fresh installs default to **Both (Wi-Fi + mobile data)** with **Allow mobile data** enabled. Using that mode can consume carrier data. Change the mode or turn off mobile data in **Network**. Existing saved preferences carry over.

## Current Android build

The latest locally built artifact is **FluxLink 1.0.0, build 15**, a debug APK for `arm64-v8a`. Its application ID is `com.fluxlink.downloader` and it requires Android 8.0 (API 26) or higher. It includes the updated launcher icon and matching light and dark splash screens on Android 12+.

- Local path: `android/app/build/outputs/apk/debug/app-arm64-v8a-debug.apk`
- SHA-256: `7628102EE31FEE0B7B923CADCED3FB106512131669768D70602A68D1A2E9F8F1`

The APK passed Android packaging, architecture, signing and launcher resource checks. Build 15 reuses the frontend and Go AAR from build 14, which passed frontend checks and the Go core, routing and mobile tests. The APK is a local build artifact. Physical-device confirmation of the latest splash and notification layouts, cellular throughput, background behavior and storage export remains pending. The workspace keeps validation history in [Development progress](local-development/DEVELOPMENT_PROGRESS.md) alongside the phase reports in a Git-ignored folder.

## How it fits together

| Path | Responsibility |
| --- | --- |
| `android/` | Kotlin Activity, WebView, Android network requests, foreground service, notifications, Keystore and file export |
| `frontend/` | Svelte app with Dashboard, Downloads, Network and Settings |
| `mobile/` and `internal/httpapi/` | Gomobile bridge, embedded frontend, and bearer-authenticated RPC and server-sent events on loopback |
| `internal/core/` and `internal/service/` | Download scheduling, progress, encrypted state and recovery |
| `internal/links/`, `internal/netpath/`, `internal/nettransport/` | Network selection, bound DNS and sockets, direct HTTP transports |

Android wraps the download-state encryption key with Android Keystore. The WebView loads bundled content from the app’s loopback server. API calls and events require bearer authentication, and native access is restricted to the trusted page. Direct downloads retain TLS validation and reject HTTPS downgrades. The desktop app, browser integration, standalone server, proxy/Xray transport, upstream updater and APK installer are excluded from FluxLink.

## Windows development

Use Windows PowerShell and the pinned tools documented in [the local Windows build plan](local-development/WINDOWS_BUILD_PLAN.md). The reviewed [PowerShell pipeline](scripts/build-android.ps1) checks and builds the frontend, embeds the assets, generates the Go mobile AAR and compiles Android. It intentionally stops before APK packaging.

After preparing the current frontend and AAR, package an ARM64 debug APK from `android/` when an APK build is requested:

```powershell
.\gradlew.bat --offline --dependency-verification=strict -PfluxlinkArm64Only=true :app:assembleDebug
```

The offline command uses the provisioned Gradle cache and Android SDK. Without the ARM64-only flag, the Gradle configuration supports ARM64, ARMv7, x86_64 and a universal debug APK. Production signing requires a configured release key.

## License and attribution

[MIT](LICENSE) © 2026 Mohamadreza ([@StrStark](https://github.com/StrStark)). Icons by [Lucide](https://lucide.dev).
