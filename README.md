# raspberry_telegram_go_bot
Go bot telegram for raspberry-pi terminal orchestrator

This repository is **public and generic**: it contains **no secrets**.

## What it does

- `/make <target>`: runs an allowlisted `make` target from your Raspberry Pi `Makefile`
- `/torrent`: guided wizard to add a torrent (magnet or `.torrent` URL) via Transmission RPC, choosing Movies vs Series destination

## Security model

- **Private-chat only**: ignores groups/channels.
- **User allowlist**: only specific Telegram user IDs can use it.
- **No arbitrary shell**: it only runs known `make` targets (parsed from `.PHONY`).
- **Confirmation gates**: destructive actions require confirmation.

## Run (dev)

```bash
cp env_template .env
go run ./cmd/bot
```

## Pi deployment (recommended)

Put secrets and instance config in your private `pi-backup` repo and use systemd + a sudo wrapper script.
