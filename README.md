# FluxLink

FluxLink is an Android download manager developed by @etioy. It can use Wi-Fi and mobile data together for eligible downloads. FluxLink runs on Android 8.0 (API 26) and later.

## Downloads and networks

- Add individual links, paste a batch of links, or share links from another Android app.
- Run parallel, segmented downloads with pause, resume, and recovery. FluxLink can hand unfinished work to an eligible network that becomes available again.
- Choose **Auto**, **Wi-Fi**, **Mobile**, or **Both** in **Network**. The tab shows network availability, measured speed, transferred bytes, and active connections.
- Follow ongoing downloads from the Android notification shade. The foreground service keeps transfers running when you leave the app, subject to Android's background limits.
- Find completed files in **Downloads / FluxLink** by default, or choose a destination through Android's folder picker. Incomplete files are staged privately.
- Use light, dark, or system appearance across Dashboard, Downloads, Network, and Settings.

Fresh installs default to **Both** with **Allow mobile data** enabled. Combined downloads can use your carrier plan. Select **Wi-Fi** or turn off **Allow mobile data** in **Network** to avoid that usage. Existing saved preferences carry over.

FluxLink binds DNS lookups and sockets to the selected Android networks. The global and per-host connection limits still apply in **Both** mode. Actual speeds depend on the links and the download server.

## Build status

The current source includes the Build 41 fixes and the removal of the in-app diagnostic controls. **FluxLink 1.0.0 (build 41)** is the latest locally packaged debug APK and predates the removal.

| Item | Value |
| --- | --- |
| Application ID | `com.fluxlink.downloader` |
| CPU architectures | `arm64-v8a`, `armeabi-v7a`, `x86_64` |
| Local universal APK | `local-development/apk-build-41/FluxLink-1.0.0-41-universal-debug.apk` |
| APK SHA-256 | `8365E75094F9161718EC728A73636A381AB9B52216E1A75729BA214DD6CEFFED` |

Build 41 passed the Go suite, Svelte checks, Android assembly, and signature verification. The diagnostic removal has passed static checks and still needs a packaged build. APKs and development logs are kept locally outside version control.

## Project layout

| Path | Responsibility |
| --- | --- |
| `android/` | Kotlin app, WebView, Android networking, notifications, Keystore, and file export |
| `frontend/` | Svelte interface |
| `mobile/` and `internal/httpapi/` | Go mobile bridge, bundled frontend, and authenticated loopback API |
| `internal/core/` and `internal/service/` | Download scheduling, progress, and recovery |
| `internal/links/`, `internal/netpath/`, `internal/nettransport/` | Network selection, network-bound DNS and sockets, and direct HTTP transport |

FluxLink encrypts download state with a key protected by Android Keystore. The bundled UI uses a bearer-authenticated loopback API, and the native bridge is restricted to the trusted page. Direct downloads validate TLS certificates and reject HTTPS downgrades. The Android app excludes the desktop client, browser integration, standalone server, proxy transport, upstream updater, and APK installer.

## Build on Windows

Use Windows PowerShell with JDK 17, Node.js 24.14.0, Go 1.27.4, Gomobile, Android SDK Platform 35, and NDK 27.2.12479018. Use a clean checkout with the tools already provisioned. The script audits and installs the locked frontend dependencies, checks and embeds the frontend, builds the Go mobile AAR, and compiles Android. [PowerShell build script](scripts/build-android.ps1)

~~~powershell
.\scripts\build-android.ps1
~~~

To package a universal debug APK after that, run the following from the same PowerShell session. Replace the example version code with one higher than the installed APK for an in-place update.

~~~powershell
Set-Location android
.\gradlew.bat --offline --dependency-verification=strict -PfluxlinkVersionCode=42 :app:assembleDebug
~~~

The universal APK is written to `android/app/build/outputs/apk/debug/app-universal-debug.apk` relative to the repository root. Add `-PfluxlinkArm64Only=true` for an ARM64-only build. An in-place update also requires the same signing identity. Release packaging requires a configured release key.

## License and attribution

FluxLink extends the upstream Go download engine and adapts its Android and Svelte components. [Advance Download Manager](https://github.com/StrStark/advance-download-manager)

Licensed under MIT, © 2026 Mohamadreza (@StrStark). [MIT License](LICENSE)

Interface icons by Lucide. [Lucide](https://lucide.dev)
