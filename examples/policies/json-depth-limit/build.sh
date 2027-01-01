#!/bin/sh
# Builds the program for the image. GOARCH names another processor than that of this
# machine, such as amd64.
set -eu

CGO_ENABLED=0 GOOS=linux go build -trimpath -o json-depth-limit .
