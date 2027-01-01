#!/bin/sh
# Builds the image and pushes it. The last line names the digest for the definition:
#
#   sh pack.sh registry.example.com/gateway/services/request-tag:1.0.0
set -eu

arch=$(go version -m request-tag | sed -n 's/.*GOARCH=//p') # that of the program
docker build --platform "linux/$arch" --tag "$1" .
docker push "$1"
