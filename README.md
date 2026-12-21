<p align="center">
  <img src="assets/app_icon_with_bg.png" alt="Miko" width="96" />
</p>

<h1 align="center">Miko</h1>

<p align="center">
  Lightweight configuration manager for <strong>Mihomo bare core + WebUI</strong> — single Go binary, Liquid Glass Web UI, zero runtime dependencies.
</p>

<p align="center">
  <a href="https://github.com/wangyuyan666/Miko/releases"><img src="https://img.shields.io/github/v/release/wangyuyan666/Miko?style=flat-square&color=5ea3ff" alt="Release" /></a>
  <img src="https://img.shields.io/badge/Go-1.22%2B-00ADD8?style=flat-square&logo=go&logoColor=white" alt="Go" />
  <img src="https://img.shields.io/badge/Platform-macOS%20%7C%20Linux%20%7C%20Windows-34d399?style=flat-square" alt="Platform" />
</p>

It stays decoupled from the Mihomo process: Mihomo runs independently via `launchd` (macOS), `systemd` (Linux), or Task Scheduler (Windows), while **Miko** handles **one-step core & Zashboard installation, local & remote profile management, quick toggles (TUN with `mips` stack / Tailscale Bypass / macOS & Windows System Proxy / live state sync), local `+rules` with `AND`/`OR`/`NOT` builder & notes, local override merging, `mihomo -t` validation, automatic backups & rollback, and REST API hot-reload**. Runtime node switching and traffic monitoring remain in Zashboard / MetaCubeXD.

## Preview

<table>
  <tr>
    <td align="center" width="58%">
      <img src="assets/app_webui.png" alt="Miko Liquid Glass Web UI" />
      <br />
      <sub><strong>Liquid Glass Web UI</strong> (<code>http://127.0.0.1:9099</code>)</sub>
    </td>
    <td align="center" width="42%">
      <img src="assets/app_command.png" alt="Miko Interactive CLI Menu" />
      <br />
      <sub><strong>Interactive CLI Menu</strong> (<code>miko</code>)</sub>
    </td>
  </tr>
</table>

---

## One-Line Install

**macOS / Linux:**

```bash
curl -fsSL https://raw.githubusercontent.com/wangyuyan666/Miko/main/install.sh | bash
```

You can also pass a remote URL or local YAML file during installation to run one-step setup and start Mihomo immediately:

```bash
curl -fsSL https://raw.githubusercontent.com/wangyuyan666/Miko/main/install.sh | bash -s -- --config https://example.com/config.yaml
```

**Windows (PowerShell):**

```powershell
irm https://raw.githubusercontent.com/wangyuyan666/Miko/main/install.ps1 | iex
```

> Supports macOS (Apple Silicon / Intel), Linux (amd64 / arm64), and Windows (amd64 / arm64). The installers download prebuilt binaries from GitHub Releases and automatically fall back to building from source if Go is available.

---

## Quick Start

Running `miko` (automatically launched right after installation) opens the interactive control menu — select **`1. Start Mihomo`** to automatically install the Mihomo core + Zashboard WebUI (if missing), apply your config, and start the background service in one step:

```bash
miko
```

Or do it in a single CLI command:

```bash
# One-step setup & start Mihomo with a remote URL or local file
miko start --config https://example.com/config.yaml

# Launch Miko's embedded Web management UI (http://127.0.0.1:9099)
miko serve --daemon               # Run in background & auto-start on login
miko serve --restart              # Restart background Web UI service
miko serve --stop                 # Stop & remove background Web UI service
miko serve                        # Or run in foreground
```

Afterwards, simply run `miko serve`, or manage everything from the CLI:

```bash
# Configure Mihomo paths and API settings (defaults: ~/.miko/mihomo/config.yaml & http://127.0.0.1:9090)
miko config set target_config ~/.miko/mihomo/config.yaml
miko config set api_url http://127.0.0.1:9090
miko config set secret "your-secret"
miko config set webui_url http://127.0.0.1:9090/ui
miko config set proxy_url http://127.0.0.1:7890   # Optional: try proxy first when fetching remote configs, fallback to direct

# Manage Mihomo core & system service (launchd / systemd)
miko core install                 # Download/upgrade official Mihomo binary
miko core install-ui              # Download/upgrade Zashboard WebUI into <work_dir>/ui
miko service install --daemon     # Register & start Mihomo service (macOS --daemon for TUN)
miko service start|stop|restart   # Control Mihomo background service
miko service status               # Check service state
miko service logs                 # View recent Mihomo logs

# Quick toggles (TUN / System Proxy) & launcher scripts
miko tun on                       # Enable TUN mode via override.yaml & hot-reload
miko tun off                      # Disable TUN mode
miko sysproxy on                  # Enable macOS/Windows system proxy
miko sysproxy off                 # Disable system proxy
miko scripts                      # Export Tinycast / Raycast shortcut scripts to ~/.miko/scripts

# Manage profiles
miko add main https://example.com/config.yaml --use --interval 24
miko add local-dev ./local.yaml
miko list                         # List all profiles
miko use main                     # Apply profile (merge override -> validate -> backup -> replace -> hot-reload)
miko sync                         # Sync the active profile (fetch remote or re-read local source)
miko sync --all                   # Sync all remote profiles
miko replace main <url-or-file>   # Replace an existing profile's source or content
miko backups                      # List automatic backups
miko rollback                     # Roll back to the latest backup
miko status                       # Show miko & Mihomo status
```

## Local Override (`override.yaml`) & Quick Toggles

Remote configs usually only define proxies and rules. **Miko** automatically fills missing `external-controller` and `external-ui` defaults on apply (without overwriting values you set), and lets you toggle **TUN (`mips` / `mixed` / `system` / `gvisor`), Tailscale Bypass, macOS/Windows System Proxy, Allow LAN, IPv6, Proxy Mode, and Mixed Port** directly from the CLI or the Liquid Glass Web UI (`http://127.0.0.1:9099` → **Override** tab), synced in real time with Mihomo's live state.

For custom YAML overrides, edit `~/.miko/override.yaml` or manage it via CLI. Maps are deep-merged recursively, and slice keys support `+key` (prepend) and `key+` (append) with automatic deduplication — e.g. `+rules`, `tun.route-exclude-address+`, and `dns.fake-ip-filter+` — so you can add custom entries without replacing the base profile's lists:

```bash
miko override show
miko override set ./my-override.yaml
```

## Directory Layout

All data is consolidated inside `~/.miko` (customizable via `MIKO_HOME`):

```text
~/.miko/
├── settings.json        # Miko settings
├── state.json           # Profile registry & active selection
├── override.yaml        # Local override snippet merged on apply
├── profiles/            # Stored local & remote profile YAMLs
├── backups/             # Automatic config snapshots
└── mihomo/              # Mihomo work_dir (config.yaml, ui/, mihomo.log)
```

---

## Command Menu

```text
Usage:
  miko                                Launch interactive control menu
  miko [--home <dir>] <command> [arguments]

Commands:
  start [--config <url|file>]         One-step setup & start (core + WebUI + config + service)
  init                                Initialize miko data directory & settings
  status                              Show miko & mihomo runtime status
  show                                Print the active merged config.yaml running in Mihomo
  add <name> <url|file> [--use]       Add a remote or local profile
  list (ls)                           List all profiles
  use <name>                          Apply profile (merge -> validate -> backup -> reload)
  sync [name | --all]                 Sync remote profile(s) or re-import local source
  replace <name> <url|file> [--use]   Replace an existing profile's source/content
  rm <name> [--force]                 Remove a profile
  backups                             List config backups
  rollback [backup-id]                Restore latest or specific backup
  override [show | set <file> | clear]
                                      Manage local override.yaml merged on apply
  tun [on | off | status]             Toggle Mihomo TUN mode via override.yaml
  sysproxy [on | off | status]        Toggle macOS system proxy (networksetup)
  config [show | set <key> <value>]   View or edit miko settings
  core <install | install-ui>         Install/upgrade Mihomo binary or Zashboard WebUI
  service <install|uninstall|start|stop|restart|status|logs>
                                      Manage Mihomo system service (launchd / systemd)
  reload                              Trigger mihomo API hot-reload
  serve [--addr 127.0.0.1:9099] [--daemon | --restart | --stop] [--config <url|file>]
                                      Start embedded Web UI (foreground or background service)
  scripts                             Export Tinycast / Raycast shortcut scripts to ~/.miko/scripts
  update                              Update miko to the latest GitHub release
  uninstall [--purge] [--keep-service]
                                      Uninstall miko binary (and optionally service/data)
  version                             Show miko version
```

---

## Releasing (Maintainers)

GitHub Actions (`.github/workflows/release.yml`) automatically builds and publishes cross-platform archives (`darwin`/`linux`, `arm64`/`amd64`) and `checksums.txt` whenever a `v*` tag is pushed:

```bash
git tag v1.0.0
git push origin v1.0.0
```
