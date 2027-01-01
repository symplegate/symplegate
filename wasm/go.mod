module github.com/andreaseri/gatewright/wasm

go 1.27.0

require github.com/andreaseri/gatewright/sdk v0.0.0

require (
	github.com/proxy-wasm/proxy-wasm-go-sdk v0.0.0-20260105142703-44c7d5847745 // indirect
	github.com/tetratelabs/wazero v1.12.0 // indirect
	golang.org/x/sys v0.51.0 // indirect
)

replace github.com/andreaseri/gatewright/sdk => ../sdk
