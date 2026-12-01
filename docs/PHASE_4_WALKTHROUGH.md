# Phase 4 walkthrough: actual Linux inspection and explicit simulation

Captured December 1, 2026 using the rebuilt CLI in the repository root. Linux operations below were **read-only**. No real package installation, service change, `/etc/infraops` creation/file write, privilege elevation or reboot was performed. Apply/verification examples are simulated; live file replacement/backup/rollback was tested only under private temporary directories.

For this walkthrough audit records were isolated with:

```bash
--history-path /tmp/infraops-phase4-validation-9VVCpb
```

The actual commands used `--format json`; the excerpts below select fields from those JSON records. Omitting the history override uses persistent `config-history/`. `/tmp` is only a verification location, not a durable production retention policy.

## 1. Validate

```bash
./bin/infraops config validate --file configs/desired-state.yaml --format json
```

Exit 0:

```json
{"targets":3,"valid":true}
```

## 2. Inspect actual Linux state

```bash
./bin/infraops config inspect --node linux-01 --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Exit 0; operation `e2dff7f50e72abe1e66166c43738c250`, `mode=linux`, `simulated=false`, `approved=false`. Curl was installed at `7.81.0-1ubuntu1.21`; cron.service was running and enabled; `/etc/infraops/example.conf` was absent. Summary: inspected 3, compliant 2, drift 1, planned/applied/failed 0. Only declared resources were inspected; this is not a full-host discovery claim.

## 3. Generate a non-mutating plan

```bash
./bin/infraops config plan --node linux-01 --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Exit 0; operation `401fb242cb54b853d6de910624b4d62c`. Summary: inspected 3, compliant 2, drift 1, planned 1, applied 0. Planned file action: atomic replacement with existing-file backup, SHA256 verification, and a requirement for pre-existing `/etc/infraops`. Desired SHA256: `308253a7936a4943d82d2f70b2482e98877ab8f2e365fb929548cc7891b25ff1`. File contents were not printed/persisted. This example did not run the missing-package APT path because curl was already installed; fake-executor tests cover that path.

Planning does not authorize execution or automatically create the parent. It is a preview, not a guarantee that privileges or prerequisites will still be valid at apply time.

## 4. Demonstrate the explicit flag and a controlled simulated change

```bash
# Deliberately refused, even though this is simulation:
./bin/infraops config apply --node windows-sim-01 --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Exit 1; operation `8aeea205b1226fc7a6afd76b399229d5`, status failed, approved false, zero inspected/applied resources. The authorization refusal survived in history.

```bash
# SIMULATION ONLY: no Linux administration or Windows change occurs.
./bin/infraops config apply --node windows-sim-01 --apply --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Exit 0; operation `bb309bc11252ab40eeab6f7806562344`, `mode=simulation`, `simulated=true`, approved true. The package, service and file each reported a SIMULATED plan and `status=applied`. Summary: inspected/drift/planned/applied 3, failed/verification_failed 0, live 0, simulated 3. There was no actual backup path because no file was written.

Live application was **not** demonstrated. It requires explicit root execution, `--apply`, a terminal and exact-node confirmation; see `CONFIGURATION.md`. No unattended live bypass exists.

## 5. Inspect verification and post-health from the same operation

The successful simulation record above contains:

```json
[
  {"resource":"curl","observed":{"present":true,"version":"1.0-sim"},"verification":"matched"},
  {"resource":"cron.service","observed":{"running":true,"enabled":true},"verification":"matched"},
  {"resource":"/etc/infraops/example.conf","observed":{"present":true,"sha256":"30c242f5631b448cd1595bc9c25ab0275340a5b9eed18779670ca399e8ee61c0"},"verification":"matched"}
]
```

This excerpt is reduced from the record, not the full CLI schema. Post-health reused the existing simulation health/service adapter through Phase 3 collection and reported `healthy=true`. It is not evidence of Windows reachability. A new CLI invocation deliberately resets simulation resource state; use the saved operation's observed fields to review this verification, not a later fresh simulation inspect.

## 6. Review persisted history across processes

```bash
./bin/infraops config history --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Exit 0. After all examples below, a new CLI process read six completed records: Linux inspect, Linux plan, refused apply, successful Windows simulation, partial lab failure and verification failure. IDs, timestamps, per-resource results and errors remained available without in-memory adapter state.

## 7. Intentional partial failure

```bash
./bin/infraops config apply --node lab-sim-01 --apply --scenario failure \
  --format json --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Expected/actual exit 1; operation `ba34580f53db232efa1e7f08b53dbcf0`. Simulated curl installation verified at `1.0-sim`; the htop operation failed intentionally and verification observed it absent. Summary: planned 2, applied 1, failed 1, verification_failed 1. Status remained failed, approval and the first completed result were preserved, and simulated post-health still ran. Healthy post-health did not hide the operation failure.

## 8. Intentional verification failure

```bash
./bin/infraops config apply --node windows-sim-01 --apply \
  --scenario verification-failure --format json \
  --history-path /tmp/infraops-phase4-validation-9VVCpb
```

Expected/actual exit 1; operation `856cc7704d18641302560fa739596854`. The adapter reported successful execution without changing its fixture; verification correctly rejected the still-missing package. Applied 0, failed 1, verification_failed 1. Remaining service/file resources were explicitly `not_applied`. This proves that a successful command return alone is not treated as convergence.

For deterministic real-file backup collision and rollback demonstrations, run the temporary-file tests rather than changing this machine:

```bash
go test -v ./internal/configuration -run 'TestSafeFiles'
```

Those tests create private temporary directories, verify exclusive backups and preserved permissions, inject verification failures for old/new files, and confirm rollback without touching `/etc` or calling administrative commands.
