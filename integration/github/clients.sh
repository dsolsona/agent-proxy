#!/bin/bash
# Package the installed Linux clients and their shared libraries offline.
set -euo pipefail
cd /
files=(bin/sh usr/bin/{sed,uname,git,gh,socat,env,head,grep,cat,mkdir,sleep} usr/lib/git-core/{git,git-remote-http,git-remote-https,git-merge,git-sh-setup,git-upload-pack,git-receive-pack})
mapfile -t libs < <(ldd "${files[@]}" 2>/dev/null | awk '/=> \// {print substr($3,2)} /^[[:space:]]*\// {print substr($1,2)}' | sort -u)
tar -chf - "${files[@]}" "${libs[@]}" | docker import - 
