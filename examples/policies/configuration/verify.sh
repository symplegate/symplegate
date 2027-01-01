#!/bin/sh
# Checks the signature of a policy with the public key of its author. The digest is that
# of the definition:
#
#   sh verify.sh author.pub registry.example.com/gateway/policies/country-allow-list@sha256:<digest>
#
# Further arguments go on to cosign: --rekor-threshold=0 accepts a signature that has no
# entry in the public log of Sigstore.
set -eu

key=$1 image=$2
shift 2
cosign verify --key "$key" "$@" "$image"
