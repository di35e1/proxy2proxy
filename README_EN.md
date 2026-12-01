# Local SOCKS5 Gateway Guide: `proxy2proxy`

## 1. Purpose and Architecture

`proxy2proxy` is a lightweight native macOS app written in Go and Objective-C (Cocoa), with no third-party dependencies. It runs a local SOCKS5 server without authentication (by default at `127.0.0.1:1080`) for browsers and command-line tools, and forwards TCP connections — and, for SOCKS5 upstreams that support UDP, UDP traffic as well — to a selected remote proxy server (`http` or `socks5`, with optional authentication) strictly through a chosen network interface (for example, `en0` or `en1`). This lets you bypass macOS interface priority and SOCKS5 authentication issues in Chromium. DNS leak protection works only when the browser sends domain names through SOCKS5 (remote DNS is enabled).
<p align="center">
<img width="652" height="362" alt="Screenshot 2026-11-25 at 13 01 58" src="https://github.com/user-attachments/assets/30e17441-7499-48e3-b12a-00ff50888100" /></p>

### Key Features

* **External `config.json` without rebuilding:** remote proxy profiles, the local port, and the default interface are set in a JSON file next to the `.app` bundle.
* **Two selectors in the window:** switch on the fly between active network interfaces (`en0 Ethernet`, `en1 Wi-Fi`, and others) and the list of remote proxy servers without restarting the service.
* **Support for `http` and `socks5` (or `socks`):** HTTP `CONNECT` and SOCKS5 (RFC 1928 / RFC 1929) with Basic or username/password authentication. The local SOCKS5 server accepts TCP `CONNECT` and `UDP ASSOCIATE`; UDP works only through a SOCKS5 upstream that supports UDP ASSOCIATE, UDP fragmentation is not supported, and BIND is not supported.
* **Hard interface binding (`IP_BOUND_IF`):** outgoing TCP and UDP sockets are bound to the selected interface index at the Darwin/macOS kernel level.
* **Live monitoring and a Dock indicator:**
  * Real-time display of active session count and current download/upload speed (`↓ ... ↑ ...`).
  * Hybrid route availability checks: successful real connections confirm status passively, while active checks against control targets run at startup, when the route changes, after errors, and when there have been no successful connections for a while.
  * A custom rounded app icon (`AppIcon.icns`) with a dynamic status indicator in the top-right corner of the Dock icon: a **green dot** when the connection is active, and a **red dot** when the connection is lost or a network error occurs.
* **Failure handling and logging:** Go panics and Cocoa exceptions (`NSException`) are caught, shown in a system dialog (`NSAlert` / `osascript`), and written to the macOS unified log (`local.di35e1.proxy2proxy`).
* **Two build modes:** a fast local build for the current architecture (`arm64` on Apple Silicon), or a universal bundle (`arm64` + `x86_64`) for use on any Mac.

```
[Browser: 127.0.0.1:1080 (SOCKS5, no password)]
                      │
                      ▼
  [proxy2proxy.app (Cocoa UI + Go Core)]
                      │  (IP_BOUND_IF socket binding to the selected enX)
                      ▼
[Interface enX] ──► [Remote proxy: http / socks5 with password] ──► [Internet]
```

## 2. Project Structure

| Path / File | Purpose |
| :--- | :--- |
| Go files (`main.go`, `settings.go`, `interfaces.go`, `status.go`, `socks.go`, `upstream.go`, `alerts.go`) | Go network core: reads `config.json`, runs the local SOCKS5 server, routes traffic to `http`/`socks5`, binds sockets with `IP_BOUND_IF`, counts traffic speed atomically (`↓`/`↑`), checks connectivity, and logs events. |
| `window_darwin.go` | CGo bridge between Go and Objective-C: window control calls, error dialogs, Dock icon status, and exported callbacks for interface and proxy selection. |
| `window_darwin.m` | Native Objective-C (Cocoa) UI: an `NSWindow` ($540 \times 218\text{ px}$), `NSPopUpButton` selectors, status labels, dynamic drawing of the rounded Dock icon with a status indicator, and `NSException` handling. |
| `config.example.json` | Configuration template. The working `config.json` is created from it manually and is not committed to git. |
| `AppIcon.icns` | App icon in macOS `.icns` format (picked up automatically at build time if it is in the project root). |
| `build_app.sh` | Fast build script for Apple Silicon only (`arm64`); packages the app into `~/Applications/proxy2proxy/proxy2proxy.app`. It does not launch the app after building. |
| `build_universal.sh` | Universal Binary build script (`arm64` + `amd64`) using `lipo`, for compatibility with both Apple Silicon and Intel Macs. |
| `go.mod` | Go module definition (`module proxy2proxy`). |

## 3. Configuring `config.json`

Copy `config.example.json` to `config.json` and edit it for your proxies. The working `config.json` is listed in `.gitignore`, so passwords in it will not end up in the repository. At startup, the app looks for `config.json` in the same folder as `proxy2proxy.app` (`~/Applications/proxy2proxy/config.json`). You do **not** need to rebuild the app when servers change — just edit `config.json` and restart the app.

Example `config.json`:

```json
{
  "listen": "127.0.0.1:1080",
  "iface": "en0",
  "proxies": [
    {
      "name": "EU SOCKS5",
      "type": "socks5",
      "addr": "203.0.113.10:1080",
      "user": "my_login",
      "pass": "my_password"
    },
    {
      "name": "US HTTP",
      "type": "http",
      "addr": "198.51.100.25:8080",
      "user": "user2",
      "pass": "pass2"
    }
  ]
}
```

### Configuration Fields

* `listen` — local SOCKS5 server address and port (default: `"127.0.0.1:1080"`).
* `iface` — BSD name of the default network interface at startup (for example, `"en0"` or `"en1"`).
* `proxies` — list of remote proxy profiles:
  * `name` — display name in the window's drop-down list (generated automatically if not set).
  * `type` — proxy type: `"socks5"` (or `"socks"`) or `"http"`.
  * `addr` — remote proxy address in `"host:port"` format. Upstream connections use IPv4 only (`tcp4`); an IPv6 upstream address is rejected during config validation.
  * `user` / `pass` — username and password (leave as `""` if authentication is not required).
* `status_check_targets` — optional list of control targets for active checks, in `"host:port"` format. If the field is absent, `example.com:443`, `example.org:443`, and `one.one.one.one:443` are used; an invalid entry is rejected during config validation.


## 4. Build Options and Icon Cache

Make sure Xcode Command Line Tools (`xcode-select --install`) and the Go version from `go.mod` are installed. The build targets macOS 12 and later. The project includes two build scripts. Both automatically include `AppIcon.icns`, copy the local `config.json` or the `config.example.json` template if the target config does not exist yet, and sign the bundle at `~/Applications/proxy2proxy/proxy2proxy.app`.

### Option A: Fast Build for the Current Mac (Apple Silicon / `arm64`)
Good for everyday development and local use on Apple Silicon; compiles a single `arm64` binary. Launch the app separately after building:

```bash
./build_app.sh
```

### Option B: Universal Build (`arm64` + `amd64`)
Builds two binaries (for Apple Silicon and Intel Macs) and combines them into a Universal Binary with `lipo`. Use this option if you plan to move the `.app` to other Macs:

```bash
./build_universal.sh
```

### Refreshing the Dock Icon Cache
If macOS keeps showing the old icon in the Dock after you replace `AppIcon.icns`, reset the cache:

```bash
touch ~/Applications/proxy2proxy/proxy2proxy.app
killall Dock Finder
```

## 5. Launch at Login (Login Items)

1. Open **System Settings** → **General** → **Login Items**.
2. Under **Open at Login**, click **+**.
3. Press `Cmd + Shift + G`, go to `~/Applications/proxy2proxy`, select **`proxy2proxy.app`**, and click **Open**.

## 6. How the Hybrid Status Check Works

The Dock indicator and the status in the window answer one question: does the current route — selected interface → selected upstream proxy → internet — work? The check is hybrid so it does not depend on a single control site and does not send unnecessary synthetic requests when real traffic has already proven that the route is alive.

1. **Passive part.** When a real client connection succeeds through the upstream (the `CONNECT` to the destination site works), the app records the success time and the dial + handshake duration for the current route. A transition to green after red or "checking connection" is shown immediately.
2. **Active part.** At startup, when the interface or proxy changes, and after a real connection error, the app immediately makes a control CONNECT through the upstream to the targets in `status_check_targets`. By default these are `example.com:443`, `example.org:443`, and `one.one.one.one:443`; the check starts with the last successful target, and success on any target means green status.
3. **Freshness and CONNECT.** The monitor wakes up every 30 seconds. The status shows the median of the last three measurements as `(CONNECT N ms)`: this is not the ping of an established connection, but the full time to open a new connection through the route — TCP to the upstream, the SOCKS5/HTTP handshake, and CONNECT to the target. The number updates no more than once per minute. In the green state, a synthetic CONNECT to refresh the measurement runs no more than once every 5 minutes if there is no fresh measurement from real traffic. In the red state, checks repeat every 30 seconds so recovery does not wait for the five-minute period. A real success counts as proof of a live route for 5 minutes, so a failed control target does not turn the status red while real connections are already working.
4. **Real connection errors.** One error to a specific site does not necessarily mean the proxy is dead, so it does not turn the status red immediately; instead, it triggers an active route recheck. If the interface is not active or has not received a normal IP address, the route is considered unavailable and traffic does not bypass the selected interface.
5. **UDP indicator.** UDP works through local SOCKS5 `UDP ASSOCIATE` if the selected upstream is SOCKS5 and itself supports UDP relay; UDP is unavailable through an HTTP upstream. In the route line, after the interface, `udp` is shown: in muted dark green if the check confirmed UDP ASSOCIATE and a DNS response through the relay, and in pale burgundy if UDP is not confirmed — the upstream has no UDP, UDP is blocked along the path, or the check has not run yet. The check runs once for the current route after a successful TCP connection and repeats when the proxy or interface changes. Read it this way: the main green/red status and the Dock dot show the TCP route, while `udp` is only a secondary hint about UDP. If the main status is green but `udp` is pale burgundy, browser TCP works, but UDP clients will not go through this profile; if the main status is red, fix the route, interface, or proxy first, and the `udp` color does not matter at that moment.

## 7. Browser and System Proxy Settings

In your browser or extension proxy settings (ZeroOmega, Proxy SwitchyOmega, Firefox), set:

* **Protocol:** `SOCKS5`
* **Server:** `127.0.0.1`
* **Port:** `1080`
* **Authentication:** empty (`proxy2proxy` handles authentication with the remote server).
* **DNS:** enable **Remote DNS** (*Proxy DNS when using SOCKS v5*) so DNS requests do not leak outside the tunnel.

You can also set `proxy2proxy` as the macOS system SOCKS proxy: **System Settings** → **Network** → active connection → **Details** → **Proxies** → **SOCKS Proxy**, server `127.0.0.1`, port `1080`. Apps that respect macOS system proxy settings will then go through `proxy2proxy`, and it will send them through the selected upstream and interface. This is not a VPN: apps with their own proxy settings, many terminal tools, and traffic that ignores the system proxy may go direct. The macOS bypass list will keep working for those apps: exceptions are applied by macOS or the app before contacting SOCKS, so bypassed hosts go direct and never reach `proxy2proxy`. There will be no loop: `proxy2proxy` itself does not use the system proxy for its upstream; it takes the upstream from `config.json` and connects to it directly through the selected interface. If you stop `proxy2proxy`, well-behaved apps will lose external connections until you start it again or turn off the system SOCKS proxy.

The local SOCKS5 server does not require a password. Keep `listen` set to `127.0.0.1:1080` if the proxy is only for this Mac; `0.0.0.0:1080` will expose it to the local network. Passwords in `config.json` are stored in plain text, so for the working file it is sensible to run `chmod 600 ~/Applications/proxy2proxy/config.json`. Upstream HTTP/SOCKS5 passwords are sent to the proxy itself without TLS unless the upstream supports a protected transport.

## 8. Useful Commands and Diagnostics

* **Launch the app:**
  ```bash
  open ~/Applications/proxy2proxy/proxy2proxy.app
  ```

* **Check the external IP through the local gateway:**
  ```bash
  curl --socks5-hostname 127.0.0.1:1080 https://ifconfig.me
  ```

* **Check that port `1080` is listening:**
  ```bash
  lsof -i :1080
  ```

* **Check UDP through the local proxy2proxy:**
  ```bash
  python3 socks5-udp-checks.py 127.0.0.1 1080
  ```
  Expected result when UDP works: `DNS via IP target: OK`, `DNS via domain target: OK`, `STUN via domain target: OK`.

* **View the error and event log:**
  ```bash
  log show --predicate 'subsystem == "local.di35e1.proxy2proxy"' --last 1h
  ```

* **Stop the app from the terminal** (or close its window with the close button / `Cmd + Q`):
  ```bash
  killall proxy2proxy
  ```

## License and Disclaimer

This project is distributed under the [MIT](LICENSE) license.  
The software is provided "AS IS," without warranties of any kind. The author is not liable for failures, traffic leaks, or any damage related to the use of this software — you use it entirely at your own risk.
