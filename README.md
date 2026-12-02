<div align="center">
  <img src=".github/assets/logo.svg" alt="kamui Logo" width="200">
  <h1>Kamui</h1>

  <a href="https://github.com/Tanq16/kamui/actions/workflows/release.yaml"><img alt="Build Workflow" src="https://github.com/Tanq16/kamui/actions/workflows/release.yaml/badge.svg"></a>&nbsp;<a href="https://github.com/Tanq16/kamui/releases"><img alt="GitHub Release" src="https://img.shields.io/github/v/release/Tanq16/kamui"></a>&nbsp;<a href="https://hub.docker.com/r/tanq16/kamui"><img alt="Docker Pulls" src="https://img.shields.io/docker/pulls/tanq16/kamui"></a><br><br>
  <a href="#features">Features</a> &bull; <a href="#screenshots">Screenshots</a> &bull; <a href="#install">Install</a> &bull; <a href="#usage">Usage</a> &bull; <a href="#notes">Notes</a>
</div>

---

kamui is a DNS blocker for a home LAN, shipped as one Go binary with an embedded web UI. Devices query it over plain DNS on port 53, and it forwards to upstreams over DNS-over-HTTPS or DNS-over-TLS.

It is not a public resolver. It serves no DoH, DoT, or DHCP, and the UI has no login, so both ports stay on the LAN.

## Features

- Block lists by URL in hosts, domain-per-line, adblock (`||domain^`, `@@||domain^`), and `*.domain` formats, each with its own on/off switch and scheduled refresh.
- Allowlist and custom blocks, with an `include subdomains` flag per entry and one-click block or unblock from the query log.
- DNS rewrites for split-horizon names, as exact or wildcard patterns answering with IPs or a CNAME.
- Upstreams over DoH, DoT, or plain DNS, tried in order with hedged fallback and a bootstrap resolver for their hostnames.
- Conditional forwarding of local domains and private reverse lookups to the router.
- CNAME-target blocking, DNS rebinding protection, and the Firefox DoH and iCloud Private Relay canaries.
- A TTL-honoring response cache, an in-memory query log with CSV and JSON export, and daily statistics.
- A global switch that turns blocking off or pauses it for 5 minutes, 1 hour, or a custom time.
- Web UI with a dashboard, query log, DNS settings, and app settings, including config export and import.
- A per-client breakdown of each top domain on the dashboard, drawn from the query log.

## Screenshots

<details>
<summary>Click to expand</summary>

### Dashboard

| Desktop | Mobile |
| :---: | :---: |
| <img src=".github/assets/dashboard-desktop.png" alt="Dashboard desktop" width="100%" /> | <img src=".github/assets/dashboard-mobile.png" alt="Dashboard mobile" width="100%" /> |

### Query log

| Desktop | Mobile |
| :---: | :---: |
| <img src=".github/assets/querylog-desktop.png" alt="Query log desktop" width="100%" /> | <img src=".github/assets/querylog-mobile.png" alt="Query log mobile" width="100%" /> |

### DNS settings

| Desktop | Mobile |
| :---: | :---: |
| <img src=".github/assets/dns-desktop.png" alt="DNS settings desktop" width="100%" /> | <img src=".github/assets/dns-mobile.png" alt="DNS settings mobile" width="100%" /> |

</details>

## Install

### Docker

```bash
mkdir -p $HOME/.kamui
```
```bash
docker run -d --name kamui \
  --network host \
  -v $HOME/.kamui:/data \
  --restart unless-stopped \
  tanq16/kamui:latest
```

On Linux, add `--user "$(id -u):$(id -g)"` so files in the mounted folder stay yours.

The UI is at `http://<host-ip>:8053`. Host networking lets kamui bind port 53 directly and lets the query log see real client IPs. The same setup as a compose file:

```yaml
services:
  kamui:
    image: tanq16/kamui:latest
    container_name: kamui
    user: "${PUID:-0}:${PGID:-0}" # on Linux, set PUID and PGID in .env
    restart: unless-stopped
    network_mode: host
    volumes:
      - ./data:/data # change as needed
```

### Release binary

Download `kamui-linux-amd64`, `kamui-linux-arm64`, `kamui-darwin-amd64`, or `kamui-darwin-arm64` from the [releases](https://github.com/Tanq16/kamui/releases) page.

```bash
sudo install -m 0755 kamui-linux-amd64 /usr/local/bin/kamui
```

### systemd

```bash
sudo useradd --system --no-create-home --shell /usr/sbin/nologin kamui
```

`/etc/systemd/system/kamui.service`:

```ini
[Unit]
Description=kamui DNS blocker
Wants=network-online.target
After=network-online.target

[Service]
User=kamui
Group=kamui
ExecStart=/usr/local/bin/kamui -config /var/lib/kamui -listen 0.0.0.0:8053
StateDirectory=kamui
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
NoNewPrivileges=true
Restart=on-failure

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl daemon-reload && sudo systemctl enable --now kamui
```

`AmbientCapabilities=CAP_NET_BIND_SERVICE` is what lets the unprivileged user bind port 53. Outside systemd, `sudo setcap cap_net_bind_service=+ep /usr/local/bin/kamui` does the same for the binary.

### Free port 53 from systemd-resolved

Most Linux hosts run the `systemd-resolved` stub listener on port 53. Turn it off and point `/etc/resolv.conf` at the real resolver list, because the default link targets the stub that no longer answers.

```bash
sudo mkdir -p /etc/systemd/resolved.conf.d
printf '[Resolve]\nDNSStubListener=no\n' | sudo tee /etc/systemd/resolved.conf.d/kamui.conf
sudo ln -sf /run/systemd/resolve/resolv.conf /etc/resolv.conf
sudo systemctl restart systemd-resolved
```

### Build from source

Needs Go 1.27 or newer, `make`, and `curl`.

```bash
make build
```

## Usage

Point the router's DHCP DNS server at the kamui host, then manage everything else from the UI. Every setting applies live without a restart.

| Flag | Env | Default | Description |
|---|---|---|---|
| `-dns` | `KAMUI_DNS` | `0.0.0.0:53` | DNS listen address, UDP and TCP |
| `-listen` | `KAMUI_LISTEN` | `127.0.0.1:8053` | Web UI and API listen address |
| `-config` | `KAMUI_CONFIG` | `~/.config/kamui` | Holds `config.json`, `kamui.snapshot`, and `lists/` |
| `-debug` | | `false` | Debug logging |

The binary alone serves the UI only on loopback. The Docker and systemd setups above pass `-listen 0.0.0.0:8053`.

### Testing on another port

Any `host:port` works for both listeners, so kamui can run beside an existing resolver without root.

```bash
./kamui -dns 127.0.0.1:15353 -listen 127.0.0.1:18053 -config ./test-data
dig @127.0.0.1 -p 15353 example.com
```

### Router side

With conditional forwarding on, kamui sends local names such as `printer.lan` and private reverse lookups to the router. The router has to answer those itself rather than send unknown ones back to kamui. On dnsmasq and OpenWrt, mark the domain local (`local=/lan/`, or "Local server" `/lan/` in LuCI) and enable `bogus-priv` so private reverse lookups stay on the router. kamui also answers NXDOMAIN to local-name queries arriving from the router's own address, which breaks the loop when the router is misconfigured.

## Notes

- **Blocking switch:** off and paused disable custom blocks, lists, and the CNAME check. Canaries, rewrites, local forwarding, special-use names, and rebinding protection stay active.
- **iCloud Private Relay:** the canary turns Private Relay off for LAN devices, which would otherwise resolve through Apple and skip both blocking and rewrites. It can be turned off in DNS settings.
- **Rebinding protection:** upstream answers pointing at private, CGNAT (`100.64.0.0/10`), loopback, or link-local addresses are dropped. Domains such as `plex.direct` are exempt by default.
- **Web UI hosts:** the UI and API answer only requests addressed to an IP, `localhost`, a rewrite name, or a name under a local domain. Any other name, such as a Tailscale MagicDNS `*.ts.net` name, needs a rewrite to reach the UI.
- **Rewrites:** a matched name answers HTTPS and SVCB queries with an empty response, and forwards other types such as TXT and SOA so ACME DNS-01 renewals keep working.
- **Query log persistence:** the query log and statistics live in memory. kamui saves them to `kamui.snapshot` on shutdown and on an interval set in Settings, 10 minutes by default. A crash or power loss drops everything since the last save, which with the interval at 0 is everything since start.
- **Unreadable snapshot:** kamui moves a `kamui.snapshot` it cannot read to `kamui.snapshot.bad`, logs an error, and starts with an empty query log.
- **Config directory:** `config.json` (mode `0600`) holds settings, lists, rules, and rewrites, and is what the UI exports and imports. `kamui.snapshot` holds a copy of the query log and statistics, and `lists/` holds the last good download of each list.
