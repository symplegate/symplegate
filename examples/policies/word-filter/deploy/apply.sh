#!/bin/sh
# Applies the files of the service to the namespace policies, which exists already:
#
#   sh apply.sh
#
# Arguments go on to kubectl, such as --dry-run=server.
set -eu

cd "$(dirname "$0")"
kubectl apply -n policies -f kubernetes.yaml "$@"
