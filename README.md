<p align="center">
  <img src="docs/branding/fluxlink.svg" width="104" height="104" alt="FluxLink app icon">
</p>

<h1 align="center">FluxLink</h1>

<p align="center">
  <strong>Two networks. One download.</strong><br>
  An open-source Android download manager that can use Wi-Fi and mobile data together.
</p>

<p align="center">
  <a href="https://github.com/etioy/FluxLink/releases/tag/v1.0.0"><img src="docs/branding/release.svg" alt="Stable release v1.0.0"></a>
  <a href="#installation"><img src="docs/branding/android.svg" alt="Android 8.0 and newer"></a>
  <a href="LICENSE"><img src="docs/branding/licence.svg" alt="MIT licence"></a>
</p>

<p align="center">
  <strong><a href="https://github.com/etioy/FluxLink/releases/download/v1.0.0/FluxLink-1.0.0-universal.apk">Download APK</a></strong> &nbsp;·&nbsp;
  <a href="#screenshots">Screenshots</a> &nbsp;·&nbsp;
  <a href="#quick-start">Quick start</a> &nbsp;·&nbsp;
  <a href="#supported-links">Protocols</a> &nbsp;·&nbsp;
  <a href="https://github.com/etioy/FluxLink/releases/tag/v1.0.0">Release notes</a>
</p>

## Key features

Developed by [@etioy](https://github.com/etioy), FluxLink splits supported files into parts and downloads them over both networks in parallel. You can also use either network on its own.

- **Control network usage.** Choose a network mode, set connection limits and track how much each network contributes.
- **Manage transfers.** Queue batches, pause and resume supported downloads, and continue in the background with a progress notification.
- **Organise files.** Search, sort, filter, set category folders and review filename conflicts before downloading.
- **Personalise the interface.** Choose your startup screen, download card layout, accent colour and theme, including AMOLED Black.

## Screenshots

*These previews use sample data. Select any screenshot to open it at full size.*

<p align="center">
  <a href="docs/screenshots/dashboard.png"><img src="docs/screenshots/dashboard.png" width="31%" alt="Dashboard with Wi-Fi and mobile speeds"></a>
  <a href="docs/screenshots/downloads.png"><img src="docs/screenshots/downloads.png" width="31%" alt="Downloads list with an active transfer"></a>
  <a href="docs/screenshots/network.png"><img src="docs/screenshots/network.png" width="31%" alt="Network selection and connection status"></a>
</p>

<p align="center">
  <a href="docs/screenshots/add.png"><img src="docs/screenshots/add.png" width="31%" alt="Add downloads, paste links or import a batch"></a>
  <a href="docs/screenshots/details.png"><img src="docs/screenshots/details.png" width="31%" alt="Active download details and network contributions"></a>
  <a href="docs/screenshots/statistics.png"><img src="docs/screenshots/statistics.png" width="31%" alt="Cumulative download statistics"></a>
</p>

<p align="center">
  <a href="docs/screenshots/sort.png"><img src="docs/screenshots/sort.png" width="31%" alt="Downloads sorted by file size and grouped by date"></a>
  <a href="docs/screenshots/settings.png"><img src="docs/screenshots/settings.png" width="31%" alt="Settings sections"></a>
  <a href="docs/screenshots/folders.png"><img src="docs/screenshots/folders.png" width="31%" alt="Storage and category folders"></a>
</p>

## Installation

**Android 8.0+ (API 26) · Version 1.0.0 · Build 10001 · ARM64, ARMv7 and x86_64**

1. Download **FluxLink-1.0.0-universal.apk** from the [official release](https://github.com/etioy/FluxLink/releases/tag/v1.0.0). The same APK covers all supported architectures.
2. Verify the APK against the [SHA-256 checksum](https://github.com/etioy/FluxLink/releases/download/v1.0.0/FluxLink-1.0.0-universal.apk.sha256). On Windows, run `Get-FileHash .\FluxLink-1.0.0-universal.apk -Algorithm SHA256`.
3. Open the APK on Android. If prompted, allow installation from the browser or file manager you used. You can revoke that permission after installation.
4. Open FluxLink and review **Network** before starting your first download.

Android can update an earlier production build signed with the same key. Debug builds use a different signing key. Before uninstalling a debug build, finish pending transfers and export any files you want to keep. Uninstalling removes private files, history and preferences.

[Quick start](#quick-start) · [Supported links](#supported-links) · [Dashboard](#dashboard) · [Managing downloads](#managing-downloads) · [Categories and folders](#categories-and-folders) · [Settings](#settings) · [Security and privacy](#security-and-privacy) · [Developer guide](#developer-guide)

> [!IMPORTANT]
> Fresh installs default to **Both** with **Allow mobile data** enabled. Downloads can use your carrier plan. To avoid mobile data charges, open **Network** and select **Wi-Fi** or turn off **Allow mobile data**. Updates preserve your saved preferences.

## Quick start

1. **Choose a network.** Open **Network** and select **Auto**, **Wi-Fi**, **Mobile** or **Both**.
2. **Add links.** In **Downloads**, tap **+** to enter a URL, paste from the clipboard, create a batch or import a TXT file with one URL per line. You can also share links to FluxLink from another app. FluxLink reads the clipboard only when you tap **Paste**.
3. **Review the download.** Check the filename, suggested category and destination. You can override the category for a single file or an entire batch.
4. **Start and monitor.** Follow progress in **Downloads**, on the **Dashboard** or in the Android notification shade. A foreground service keeps transfers running when you leave the app, subject to Android’s background limits.
5. **Find the file.** Completed files go to **Downloads / FluxLink** by default. Use **Settings → Storage and files** to choose another destination through Android’s folder picker. Unfinished files stay in private staging storage.

Use **Settings → Exit App** to close FluxLink. When transfers are running or queued, choose whether to continue in the background, pause and exit, or cancel.

### How network selection works

The **Network** tab shows availability, measured speed, transferred bytes and active connections for each network. FluxLink binds DNS lookups and sockets to the selected Android networks. When an eligible network reconnects, it can take on unfinished segments.

Global and per-host connection limits still apply in **Both** mode. Actual throughput depends on each network and the download server.

## Supported links

| Source | Requirements and behaviour |
| --- | --- |
| HTTP and HTTPS | Use a direct file URL. Unencrypted HTTP requires confirmation. |
| GitHub, Google Drive and Dropbox | GitHub release assets and public Google Drive or Dropbox file shares are supported. If a link opens an interactive login or confirmation page, supply a direct download URL. |
| Signed and temporary links | Keep the full URL private and use it before it expires. |
| FTP | Anonymous access only. Unencrypted FTP requires confirmation. |
| FTPS | Implicit TLS on port `990` by default. Specify port `21` for explicit TLS. |
| SFTP | Enter the username and password in the form. Obtain the server’s **SHA256** SSH host-key fingerprint independently from its operator and enter it for verification. |

FTP and FTPS use passive transfers. Segmentation and resume depend on server restart support and available file size and modification metadata. Non-resumable transfers restart from the beginning.

FluxLink supports direct files. HLS, DASH, torrents and magnet links are unsupported.

> [!WARNING]
> Never put passwords in URLs or imported files. The download details screen masks sensitive information, but copying the original URL copies the full link, including any signed parameters.

## Dashboard

The Dashboard shows current and peak speeds, active connections and a rolling **60-second graph** with separate lines for combined, Wi-Fi and mobile throughput. The network cards and contribution bar show each network’s current share of the transfer speed.

| Section | What you can do |
| --- | --- |
| **Active downloads** | Tap a preview to inspect a transfer, or choose **View all** to open Downloads. |
| **Download overview** | Expand the current counts and tap a status to filter the Downloads list. |
| **Download statistics** | Review cumulative traffic, successful completions, average active speed, highest combined speed and the tracking start date. |

### What the statistics count

The tracking date marks the first recorded activity period or your last reset. FluxLink counts newly written download bytes, including repeated and background transfers. It does not estimate earlier activity from files already on the device.

- Removing files or clearing download history preserves cumulative statistics.
- **Reset statistics** requires confirmation. It starts a new tracking period without deleting files, clearing history or interrupting active downloads.
- Android saves totals periodically and when activity changes. Abrupt process termination can lose the latest unsaved samples.

## Managing downloads

### Find and sort files

Search by filename and combine category and status filters. The matching count updates as you type. Category totals always include every download in the category, even when other filters hide some results.

Sort by filename, file size, date added, completion date, progress or status in either direction. You can also restore queue order or group files by date added under **Today**, **Yesterday** and **Older**. FluxLink remembers sorting and grouping locally.

### Card actions

| Gesture | Action |
| --- | --- |
| Tap | Open download details. Drag the handle to expand or dismiss the sheet. |
| Swipe right | Reveal **Pause** or **Resume**, depending on the download status. |
| Swipe left | Reveal **Remove**, plus **Edit** for paused downloads or **Rename** for completed files. |
| Long-press | Enter selection mode to pause, resume or remove several downloads together. |

Swiping reveals actions. Tap an action to use it. Removal always requires confirmation. Tap outside the card, swipe another card or press Android Back to close the actions. The regular card controls remain available when swipe actions are disabled.

**Selection mode** disables swiping. Uncheck the last selected item, tap **Deselect all** or press Android Back to exit. Removing an entry deletes its unfinished parts. Completed files stay on disk unless you check **Also delete downloaded files**.

### Inspect a transfer

Active download details show combined speed, remaining size, estimated finish and each network’s speed, transferred bytes and active connections when available. The contribution bar reflects current speed. Expand **Technical details** to inspect segments and connection limits.

### File conflicts and editing

- Before adding a download, FluxLink checks the destination and existing jobs. A matching name alone does not establish identical contents. Depending on the conflict, you can open the existing file, resume an unfinished download, use a numbered filename, confirm replacement or cancel.
- **Paused downloads** support filename and URL edits. FluxLink keeps progress after a URL change only when it can verify the same resumable HTTPS resource, size and strong ETag. If a restart is necessary, you must confirm the reset.
- **Completed downloads** support filename changes only. Choose **Rename** from the card menu or **Rename file** in details. FluxLink renames the exported file in its original folder and updates its history. It keeps the extension by default and rejects naming conflicts. If export is pending, finish exporting first.
- Use **Open**, **Share** or **Export** from completed-file details. Sharing uses the Android share sheet and temporary read access to the exported file. The folder shortcut tries the original destination and falls back to Android Downloads if direct navigation is unavailable.

## Categories and folders

Tap **All Downloads** or the current category on the Downloads screen to open the category sheet. Choose **Create Category** to add up to four custom categories. Built-in categories do not count towards this limit. FluxLink keeps any existing categories above the limit and allows new ones once you have fewer than four.

### How FluxLink chooses a category

**Enable automatic categorisation** is on by default under **Settings → Storage and files**. FluxLink applies these rules in priority order.

1. **Manual choice.** Choose a category before starting a download or batch. For an existing download, open **… → Change category**. Select **Automatic** to remove the override.
2. **Custom extension rules.** Edit a custom category and enter extensions such as `mkv, mp4`. If several rules match, the first matching custom category wins.
3. **Built-in detection.** FluxLink uses the file extension and available MIME information. With automatic categorisation disabled, unassigned downloads appear under **Other**.

Rename or delete custom categories in the category sheet. Deleting a category returns its downloads to automatic classification and leaves the files untouched. Android stores the names, rules and assignments in private preferences independent of the engine’s local port.

### Save new downloads in category folders

**Use category folders** is off by default. To organise new files by category, follow these steps.

1. Open **Settings → Storage and files** and enable **Use category folders**.
2. Choose a category and enter one subfolder name. For example, setting **Videos** to `Cinema` saves new videos under `Downloads / FluxLink / Cinema` when using the default destination.
3. Tap **Save folder**. To use the category name again, clear the custom name and save.

Subfolders use your current download destination as their parent. FluxLink checks the resolved folder for conflicts. Changing rules, assignments or folder settings never moves previously exported files.

## Settings

| Section | Controls |
| --- | --- |
| **Appearance** | Choose System, Light, Dark or AMOLED Black. Preview seven accent colours or restore the default appearance. |
| **Display preferences** | Preview Compact, Comfortable or Detailed cards, choose visible metrics, select MB/s, MiB/s or Mbps, and start on Dashboard or Downloads. |
| **Download preferences** | Set simultaneous downloads, retries and the global speed limit. |
| **Network and connections** | Adjust connection limits and open the Network screen. |
| **Storage and files** | Choose the download folder, manage category rules and configure subfolders. |
| **Gestures and interactions** | Toggle **Enable Swipe Actions** and decorative animations. |
| **Advanced and diagnostics** | Check the local engine connection, version and platform. |
| **About FluxLink** | View the app version, development credits, source repository, open-source licences and third-party acknowledgements. |

## Security and privacy

- Android Keystore protects the key used to encrypt download state.
- The bundled interface uses a bearer-authenticated loopback API. Only the trusted page can access the native bridge.
- Direct downloads validate TLS certificates and reject HTTPS downgrades.
- The Android app excludes the desktop client, browser integration, standalone server, proxy transport, upstream updater and APK installer.
- Download servers can see requests from each network in use. Keep signed links private and prefer encrypted protocols. Files exported to shared storage follow Android’s access rules.

## Developer guide

### Project layout

| Path | Responsibility |
| --- | --- |
| `android/` | Kotlin app, WebView, Android networking, notifications, Keystore, and file export |
| `frontend/` | Svelte interface |
| `mobile/` and `internal/httpapi/` | Go mobile bridge, bundled frontend, and authenticated loopback API |
| `internal/core/` and `internal/service/` | Download scheduling, progress, and recovery |
| `internal/fileproto/` | FTP, FTPS and SFTP handlers |
| `internal/links/`, `internal/netpath/`, `internal/nettransport/` | Network selection, network-bound DNS and sockets, and direct HTTP transport |

### Build on Windows

Start from a clean checkout with the following tools already installed.

| Tool | Version |
| --- | --- |
| Shell | Windows PowerShell |
| JDK | 17 |
| Node.js | 24.14.0 |
| Go | 1.27.5 with Gomobile. Extract the [verified Windows AMD64 archive](https://go.dev/dl/) into `%LOCALAPPDATA%\FluxLinkBuild\tools\go1.27.5` so it contains `go\bin\go.exe`. |
| Android SDK | Platform 35 |
| Android NDK | 27.2.12479018 |

Verify the Windows AMD64 ZIP against the [official SHA-256](https://go.dev/dl/) (`d32fac0b088b92c35df5c230fd5e8a71f3b68c5196c5c53dd349cbcb989e1847`). Build both mobile tools from this checkout with Go 1.27.5 using `go install golang.org/x/mobile/cmd/gomobile golang.org/x/mobile/cmd/gobind` and `GOBIN` set to `%LOCALAPPDATA%\FluxLinkBuild\tools\go1.27.5\mobile-bin`. The PowerShell script checks the compiler, module revision and checksum.

**1. Compile the application.** From the repository root, run the [PowerShell build script](scripts/build-android.ps1). It audits and installs the locked frontend dependencies, checks and embeds the frontend, builds the Go mobile AAR and compiles Android.

~~~powershell
.\scripts\build-android.ps1
~~~

**2. Package a universal debug APK.** Continue in the same PowerShell session. Debug builds cannot update the official release.

~~~powershell
Set-Location android
.\gradlew.bat --offline --dependency-verification=strict :app:assembleDebug
~~~

The universal APK is written to `android/app/build/outputs/apk/debug/app-universal-debug.apk` relative to the repository root. Add `-PfluxlinkArm64Only=true` for an ARM64-only build. Release packaging requires a configured release key.

## License and attribution

**FluxLink contributions** © 2026 @etioy, distributed under the [MIT licence](LICENSE). These include the FluxLink interface and branding, Android integration improvements, network recovery and statistics, secure storage and file organisation.

**Upstream foundation** — [Advance Download Manager](https://github.com/StrStark/advance-download-manager) provided the segmented Go download engine, initial multi-network support and Android socket binding, Go mobile bridge, Android WebView and foreground service, and Svelte interface components that FluxLink adapts.

- [Upstream MIT License](LICENSE) · Copyright (c) 2026 Mohamadreza (StrStark)
- Interface icons from [Lucide](https://lucide.dev), including Feather-derived icons.
- [Go dependency notices](android/app/src/main/assets/licenses) and [additional third-party notices](frontend/src/notices) are available offline in **Settings → About FluxLink**.
