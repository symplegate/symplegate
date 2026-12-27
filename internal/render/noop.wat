;; A policy that does nothing. Envoy loads the modules when it checks a
;; configuration, and gwr has none of the real ones (spec 003, Validation with
;; Envoy). Envoy refuses a module without the version of the interface, a
;; memory or proxy_on_memory_allocate.
;; Build: wat2wasm internal/render/noop.wat -o internal/render/noop.wasm
(module
  (memory (export "memory") 1)
  (func (export "proxy_abi_version_0_2_1"))
  (func (export "proxy_on_vm_start") (param i32 i32) (result i32) (i32.const 1))
  (func (export "proxy_on_configure") (param i32 i32) (result i32) (i32.const 1))
  (func (export "proxy_on_memory_allocate") (param i32) (result i32) (i32.const 0)))
