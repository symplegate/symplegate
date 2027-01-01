#!/bin/sh
# Copies a policy into the registry of the platform, and its signature with it. The digest
# stays, so the definition needs only the new image:
#
#   sh mirror.sh registry.example.com/gateway/policies/country-allow-list@sha256:<digest> \
#     mirror.example.com/policies/country-allow-list:1.0.0
#
# Further arguments go on to oras.
set -eu

from=$1 to=$2
shift 2
oras cp --include-referrers "$@" "$from" "$to"
