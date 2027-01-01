#!/bin/sh
# Signs the digest that pack.sh has printed, with the key pair of the author:
#
#   sh sign.sh registry.example.com/gateway/policies/country-allow-list@sha256:<digest>
#
# cosign generate-key-pair writes the pair once. cosign.pub goes to every platform team.
# cosign.key stays out of the repository, and COSIGN_PASSWORD holds its password.
#
# cosign also writes an entry into the public log of Sigstore. For a private policy, pass
# --signing-config with the file that cosign signing-config create writes. Further arguments
# go on to cosign.
set -eu

image=$1
shift
cosign sign --key cosign.key "$@" "$image"
