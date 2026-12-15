#!/usr/bin/env bash
# Worker-only checks. The helper removes the seed home and its build caches.
set -euo pipefail
go mod download
go mod verify
make check
