module github.com/andreaseri/gatewright/wasm

go 1.27.0

require (
	github.com/andreaseri/gatewright v0.0.0
	github.com/proxy-wasm/proxy-wasm-go-sdk v0.0.0-20260105142703-44c7d5847745
)

require github.com/tetratelabs/wazero v1.7.2 // indirect

replace github.com/andreaseri/gatewright => ../
