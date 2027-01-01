#!/bin/sh
# Builds the image and pushes it. The last line names the digest for the files in deploy/:
#
#   sh pack.sh registry.example.com/gateway/services/word-filter:1.0.0
set -eu

arch=$(go version -m word-filter | sed -n 's/.*GOARCH=//p') # that of the program
docker build --platform "linux/$arch" --tag "$1" .
docker push "$1"
