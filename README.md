# Raspberry Telegram Go Bot

A lightweight Telegram bot for orchestrating Raspberry Pi operations via secure command execution and torrent management. Built with Go for **super low RAM usage** and optimal performance on resource-constrained devices.

## 🏗️ Architecture

```
cmd/bot/main.go          → Entry point, Telegram bot initialization
internal/
├── app/                 → Core application logic & command handlers
├── config/              → Environment-based configuration
├── makefile/            → Makefile parsing & execution
├── torrent/             → Torrent preview & management
└── transmission/        → Transmission RPC client
```

**Design Principles:**

- Single binary deployment (no runtime dependencies)
- Minimal memory footprint (~5-10MB RAM typical)
- Stateless request handling with in-memory user state
- Thread-safe execution with global mutex for make/torrent operations

## 🛠️ Technologies

- **Go 1.22** - Compiled language for efficiency and low resource usage
- **Telegram Bot API** (`go-telegram-bot-api/v5`) - Bot framework
- **Transmission RPC** - Custom HTTP client for torrent management
- **Bencode** (`jackpal/bencode-go`) - Torrent metadata parsing

## ⚡ Features

### Commands

- **`/make <target>`** - Execute allowlisted Makefile targets
  - Only runs `.PHONY` targets parsed from your Makefile
  - Supports confirmation gates for destructive operations
  - Configurable timeout (default: 900s)
  - Backend options: direct execution or sudo-wrapper

- **`/torrent`** - Guided torrent addition wizard
  - Supports magnet links and `.torrent` URLs
  - Interactive destination selection (Movies/Series)
  - Preview before confirmation (name, size, free space)
  - Automatic metadata fetching for magnets

- **`/help`** or **`/start`** - Show available commands
- **`/cancel`** - Cancel current operation flow

### Security Model

- **Private-chat only**: Ignores groups/channels
- **User allowlist**: Only specific Telegram user IDs can use it
- **No arbitrary shell**: Only runs known `make` targets (parsed from `.PHONY`)
- **Confirmation gates**: Destructive actions require explicit confirmation
  - Confirmation required for: `reboot`, `shutdown`, `ha-clean`, `restore`, `upgrade`, `backup-push`

### Low RAM Usage

- **Single binary**: No runtime interpreters or heavy frameworks
- **Minimal dependencies**: Only essential libraries
- **Efficient memory management**: Go's garbage collector optimized for small footprint
- **No persistent state**: Stateless design with ephemeral user state
- **Typical usage**: ~5-10MB RAM (vs 50-100MB+ for Python/Node.js bots)

## 🚀 Quick Start

### Development

```bash
cp env_template .env
# Edit .env with your BOT_TOKEN and ALLOWED_USER_IDS
go run ./cmd/bot
```

### Production Deployment (Raspberry Pi)

1. Build binary: `go build -o bot ./cmd/bot`
2. Configure via `.env` or systemd `EnvironmentFile`
3. Run as systemd service with sudo wrapper script for privileged operations

See `env_template` for all configuration options.

## 📋 Configuration

Key environment variables:

- `BOT_TOKEN` - Telegram bot token (required)
- `ALLOWED_USER_IDS` - Comma-separated Telegram user IDs (required)
- `MAKEFILE_PATH` - Path to your Makefile (default: `/home/carlosedm10/Makefile`)
- `ACTION_BACKEND` - `direct` or `sudo-wrapper` (default: `sudo-wrapper`)
- `TRANSMISSION_RPC_URL` - Transmission RPC endpoint
- `MOVIES_DIR` / `SERIES_DIR` - Torrent download destinations
