#!/bin/sh
# Builds the image and pushes it. The last line names the digest for the definition:
#
#   sh pack.sh registry.example.com/gateway/services/json-depth-limit:1.0.0
set -eu

arch=$(go version -m json-depth-limit | sed -n 's/.*GOARCH=//p') # that of the program
docker build --platform "linux/$arch" --tag "$1" .
docker push "$1"
