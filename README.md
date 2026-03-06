# Fettle

Fettle is a high-precision, hierarchical status monitoring tool designed for home labs and server enthusiasts. It provides a real-time, color-coded TUI (Terminal User Interface) and a background server mode to track the health of your servers, containers, and hardware.

[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](https://opensource.org/licenses/MIT)

## 🚀 Key Features

- **Hierarchical Configuration:** Group checks by server. Define IPs, users, and SSH keys once; children inherit them automatically.
- **Smart Skipping:** If a server's primary Ping (ICMP) check fails, Fettle automatically skips all subsequent checks for that host, preventing wasted time and SSH timeout storms.
- **Multi-Protocol Monitoring:**
    - **Infrastructure:** ICMP Ping, TCP Ports, HTTP Status.
    - **Docker:** Case-insensitive container status (Running, Healthy, Exited).
    - **Hardware:** Disk usage (`df`), SMART SSD/NVMe wear leveling, NVIDIA GPU stats (VRAM, Temp, Load), RAID health.
    - **System:** Pending Updates (with ESM/Phased filtering), Kernel errors (via `journalctl`), Network bandwidth (real-time MB/s), Systemd service status, and Reboot requirements.
- **Interactive TUI:** A sleek, Bubbletea-powered dashboard with full-row highlighting, dynamic resizing, and manual refresh.
- **Proactive Alerts:** Integrated webhook notifications with state tracking (notifies on failure after $N$ attempts and on recovery).
- **Headless Server Mode:** Run as a background daemon with a built-in JSON API for integration with other dashboards.

---

## 📦 Installation

Ensure you have [Go](https://golang.org/doc/install) installed (1.21+ recommended).

```bash
git clone https://github.com/sottey/fettle.git
cd fettle
go build -o fettle main.go
sudo mv fettle /usr/local/bin/
```

---

## 🛠 Configuration

Fettle looks for a configuration file at `~/.config/fettle/config.json`.

### Example Hierarchical Config

```json
{
  "alerts": {
    "webhook_url": "https://discord.com/api/webhooks/...",
    "failures": 2,
    "cooldown": 60
  },
  "servers": [
    {
      "name": "Grump",
      "target": "192.168.7.233",
      "user": "sottey",
      "ignore_esm": true,
      "checks": [
        { "type": "icmp" },
        { "type": "updates", "ignore_phased": true },
        { "type": "docker", "container": "8080-GetHomepage" },
        { "name": "Storage", "type": "disk", "path": "/mnt/storage" },
        { "name": "Boot Wear", "type": "smart", "device": "/dev/nvme0n1" }
      ]
    }
  ]
}
```

### Check Types Reference

| Type | Description | Required Fields |
| :--- | :--- | :--- |
| `icmp` | Ping check | - |
| `tcp` | Port connectivity | `port` |
| `http` | HTTP 200 OK check | `target` (URL) |
| `docker` | Container status | `container` (name) |
| `disk` | Filesystem usage | `path` |
| `smart` | SSD/NVMe wear life | `device` (e.g. /dev/nvme0) |
| `updates` | Pending apt updates | `ignore_esm`, `ignore_phased` |
| `systemd` | Service status | `service` |
| `gpu` | NVIDIA metrics | - |
| `network` | Bandwidth (MB/s) | `interface` (auto-detects if empty) |
| `kernel` | Recent log errors | - |
| `reboot` | Check if reboot req | - |

*Note: Some checks (`smart`, `kernel`, `docker`) may require the user (in the example, `sottey`) to have passwordless `sudo` or specific group permissions on the target server.*

---

## ⌨️ Usage

### Standard Dashboard (Watch Mode)
```bash
# Refresh every 10s, clear screen, sort by status
fettle -w -d 10 --clear --sort status
```

### Single Run (Table Output)
```bash
fettle --server grump --type disk
```

### JSON Export
```bash
fettle --json | jq
```

### Server Mode (API)
```bash
# Start background API on port 8080
fettle --server-mode --port 8080

# Query specific server via API
curl "http://localhost:8080/status?server=grump"
```

### Flags
- `-w, --watch`: Enable interactive TUI.
- `-d, --duration`: Seconds between refreshes (default 30).
- `-H, --height`: Max lines for the table (default 30).
- `-W, --width`: Total width of the output (default 150).
- `-s, --sort`: Sort by `name`, `target`, or `status`.
- `-S, --server`: Filter results by server name.
- `-T, --type`: Filter results by check type.
- `-j, --json`: Output results as JSON and exit.
- `-n, --notify`: Enable webhook notifications.
- `--clear`: Clear terminal before each refresh.

---

## 🤝 Contributing

1. Fork the Project
2. Create your Feature Branch (`git checkout -b feature/AmazingFeature`)
3. Commit your Changes (`git commit -m 'Add some AmazingFeature'`)
4. Push to the Branch (`git push origin feature/AmazingFeature`)
5. Open a Pull Request

## 📄 License

Distributed under the MIT License. See `LICENSE` for more information.

Created with ❤️ by [sottey](https://github.com/sottey)
