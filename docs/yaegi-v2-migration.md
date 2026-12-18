# Yaegi v2 migration

HUB replaces Yaegi v0.16.3 with [v2.0.2](https://github.com/traefik/yaegi/tree/v2.0.2).
The [upstream v2 announcement](https://github.com/traefik/yaegi/releases/tag/v2.0.0)
describes the new VM as experimental. Test custom plugins before rolling out the new HUB binary.

## What changes for operators

- The nine examples under `config/plugin` load unchanged. Keep `package plugin`, the existing
  `Eval` signatures, the plugin name, and the `AgentSmith-HUB/pluginapi/redis` import.
  Native HUB plugins bypass Yaegi.
- Loading needs a writable OS temp directory. For read-only containers, mount a writable
  `/tmp` or set `TMPDIR`. HUB writes a private module per load, then removes the directory
  on success or failure. The target host needs no Go installation or module downloads.
- Plugins that import `flag` can keep using `flag.Lookup("config_root")`. HUB copies the
  configured path into the VM's private flag set before plugin variable initialization.
  Other host flags are not copied. A plugin calling `flag.Set` changes its own copy only.
  For an unset or empty host path, the VM has no injected flag.
- Review uses of `os/exec`, `unsafe` and `plugin`. HUB rejects these imports. Other
  process-level functions can also be restricted by the VM. Only install trusted plugins.
  Plugins can still access files, environment variables and network services.
- Verify and Inspect parse and type-check with the embedded Go standard library and HUB
  Redis declarations. They do not run variable initializers or `init`. Only loading the VM
  checks VM-specific restrictions and executes initialization. Use the plugin test endpoint
  with test credentials and representative inputs before rollout. A test VM has independent
  Go globals, but can still write to the same Redis keys and external systems.
- Monitor plugin load failures, invocation errors, latency and memory on a staging node.
  Retain the previous binary and compatible plugin sources for rollback. HUB never retries
  a failed initialization on a second runtime. Reverting the binary cannot undo external writes.

## Implementation

Each installed version shares one VM across calls. Identical installs reuse it. Replacements
publish only after initialization and a successful commit. Existing rules and in-flight
calls keep their old instance until released. HUB closes discarded candidates and manual
test instances explicitly and uses Go cleanup for retired instances. Cleanup timing depends
on garbage collection. Protect shared mutable state with locks. Keep initialization short
and idempotent, since a failed commit can follow a successful initializer.

Fixed-arity calls go directly to the VM. An adapter packs variadic arguments into a slice.
HUB validates argument counts and event types before entering the VM.
This prevents a missing argument value from silently matching a numeric zero.
The Redis bridge registers native functions once. An interpreted wrapper binds each plugin's
namespace during initialization and calls. No per-request changes to a global namespace are needed.

Agent calls and manual tests pass their contexts to the VM. Cancellation can interrupt
interpreted work and sleeps. Set timeouts on native network calls and avoid indefinite
lock waits. Cancellation cannot reliably interrupt blocking host code.

## Local measurements

Apple M4, macOS arm64, Go 1.27.5, two Go scheduler threads. Medians of five fresh processes
per version, alternating order, 300 ms per warm benchmark. Same benchmark source and HUB
code outside the runtime adapter. These are serial plugin timings with no network I/O.

| Operation | v0 time | v2 time | v0 bytes/op | v2 bytes/op |
| --- | ---: | ---: | ---: | ---: |
| Warm read-only verification | 1.531 ms | 11.28 µs | 2,085,288 | 15,078 |
| Load a new check plugin | 1.802 ms | 1.642 ms | 2,117,250 | 261,689 |
| String prefix check | 702 ns | 463 ns | 640 | 682 |
| Example addAssetInfo returning a map | 980 ns | 1,434 ns | 1,176 | 2,626 |
| Score five indicators with string checks | 5.12 µs | 2.60 µs | 2,944 | 2,712 |

Load times varied from 1.27 to 3.24 ms in v0 and 1.40 to 4.75 ms in v2, so the
small difference in load medians is inconclusive. All five v2 indicator-scoring runs
were faster than the fastest v0 run. The map enrichment timing ranges overlap.

Verification measures the read-only implementation of each version. It excludes VM
initialization in v2. A separate cold benchmark loads distinct instances of the same
prefix check and measures the increase in live Go heap after GC. Heap figures exclude
binary mappings and other process memory.

| Metric | v0 | v2 |
| --- | ---: | ---: |
| First load in a fresh process | 1.48 ms | 39.44 ms |
| Live heap increase with one instance | 1,338 KiB | 12,604 KiB |
| Live heap increase with 32 instances | 41,648 KiB | 15,483 KiB |
| Stripped HUB executable | 77.5 MiB | 89.9 MiB |

v2 has a higher fixed cost and a smaller incremental heap footprint here. Prefer native
checks before frequent, simple map enrichments. Test actual event shapes before predicting
pipeline throughput. These measurements do not cover Linux, network I/O or end-to-end EPS.

Run from `src` with the platform's librure linker settings. To compare with v0,
copy only `plugin/yaegi_bench_test.go` into a checkout using the previous runtime.
Start a fresh process for each sample.

```sh
go test ./plugin -run '^$' -bench '^BenchmarkYaegi' -benchmem -cpu=2 -benchtime=300ms -count=1
go test ./plugin -run '^$' -bench '^BenchmarkPluginResident$' -cpu=2 -benchtime=1x -count=1
```
