#!/bin/sh
# Starts the gateway and the service on this machine. gateway.yaml is the file that
# spg workload render has written, next to this script:
#
#   sh up.sh
#
# Arguments go on to docker compose up.
set -eu

cd "$(dirname "$0")"
docker compose -f gateway.yaml -f compose.yaml up -d --wait "$@"
