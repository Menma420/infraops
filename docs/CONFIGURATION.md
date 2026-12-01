# Phase 4 configuration management

## Scope and architecture

The bounded workflow is inspect → compare → plan → approve → apply → verify → audit. `internal/configuration` owns desired-state parsing and the workflow. Linux/simulation adapters implement only `Inspect`, `Plan`, `Apply` and `Simulated`; existing health/patch interfaces are unchanged. No remote transport, generic command runner exposed to users, privileged daemon, frontend, database or Phase 5 functionality is included.

Inventory resolution remains authoritative. A manifest uses `mode: linux` for live local Linux and `mode: simulation` for Windows/lab. Mode may be omitted to inherit inventory/global resolution. An explicit mismatch is rejected; `mode: live` is not a supported synonym. Live nodes must identify localhost, a loopback address or the exact local hostname. No DNS resolution is used to relabel the local machine as remote.

## Desired-state schema

See `configs/desired-state.yaml`. The parser accepts exactly one YAML document, version 1, known fields only, at least one target and at least one resource per target. Unknown/duplicate target names, duplicate resources, invalid states/names and incompatible modes are rejected. `cron` and `cron.service` normalize to one identifier and cannot be declared twice.

- `packages`: `name`, `state: present`. No remove, upgrade, arbitrary versions, holds or cache refresh.
- `services`: `name`, `state: running|stopped|enabled|disabled`, optional boolean `enabled`. Running state and enablement are independent. An `enabled` state conflicting with the boolean is invalid. Only `.service` units are supported; bare names gain that suffix.
- `files`: `path`, `content` and/or lowercase SHA256 `checksum`. Empty content is valid; content and checksum must agree if both are present. Audit/JSON output includes the digest, never content. A checksum-only declaration can inspect/verify compliance but produces a planning error if drift needs repair without source bytes.

Only direct `/etc/infraops/NAME.conf` files are permitted, not nested paths or arbitrary allowlists. Both new and existing file content are bounded to 64KiB. Only declare non-secret application configuration. The parent must already exist; the CLI does not create it or any other management root automatically.

## CLI reference

Run from the repository root:

```bash
go build -o bin/infraops ./cmd/infraops
./bin/infraops config validate --file configs/desired-state.yaml
./bin/infraops config inspect --file configs/desired-state.yaml --node linux-01
./bin/infraops config plan --file configs/desired-state.yaml
./bin/infraops config plan --node windows-sim-01 --format json
./bin/infraops config apply --node windows-sim-01 --apply
./bin/infraops config apply --node lab-sim-01 --apply --scenario failure
./bin/infraops config apply --node windows-sim-01 --apply --scenario verification-failure
./bin/infraops config history
./bin/infraops config history --node linux-01 --format json
```

`inspect` requires a node and inspects **only resources explicitly declared in the desired file**, not arbitrary host configuration. `plan` is the normal dry-run: inspection and read-only APT simulation only. Neither mutates managed resources, though both persist audits. `validate` performs schema/inventory/path validation without executing commands or creating operation records. `--node` optionally filters plan/apply; without it all declared targets are processed sequentially. `--format` is table or JSON; operation/history JSON is consistently an array, including partial/failure results. Validation JSON is `{ "valid": true, "targets": N }`. Errors return nonzero and also go to stderr.

The main runtime YAML supports optional `config_history_path` (default `config-history`). `--history-path` overrides it for these commands. Existing inventory, timeout, concurrency, patch-history and monitoring configuration files retain compatibility. Configuration work is sequential even though other subsystems use concurrency. The runtime timeout bounds each adapter operation; the shared executor also bounds subprocesses. Use `--config configs/patching.yaml` deliberately for slower APT planning. Collection interval is not a configuration operation timeout.

## Apply authorization and verification

`apply` without `--apply` fails before inspection or mutation and records the refused operation. For live changes, input must be a terminal and the operator must type **exactly** `apply NODE` after reviewing resource identifiers, previous/desired state and candidate versions. There is no `--yes` or piped approval. Simulated changes require the flag but no terminal; their records and every resource carry `simulated=true` and actions say SIMULATED. `--scenario` is refused for any selected live node.

Live application requires the operator to start InfraOps with root permissions explicitly. InfraOps never executes sudo or elevates itself. This is an operator maintenance-window example, **not a command executed during development**:

```bash
sudo ./bin/infraops --config configs/patching.yaml config apply \
  --file configs/desired-state.yaml --node linux-01 --apply
# Review the complete plan, then type: apply linux-01
```

There is no unattended live apply. Audit initialization, plan and approval persistence must succeed before mutation. Each resource is reinspected immediately before application; changed state blocks it and requires a new plan. Resource intent is persisted before execution, then actual state is verified and persisted after execution. Mutation stops after the first resource failure; completed earlier results remain, and later resources are `not_applied`. A failing target does not discard other target records.

APT inspection uses `dpkg-query`; a precise missing-package diagnostic means absent, while permission, database and transitional package states are errors. New-package planning reuses the Phase 2 C-locale APT parser in an opt-in installation mode. Each package is planned separately with `apt-get --simulate --no-remove --no-upgrade install NAME`. A plan may change only that explicitly declared missing package; dependencies/upgrades/removals are refused. After approval, simulation is repeated and the exact candidate must match. Actual install arguments include a version pin, no removal/upgrade and no implicit elevation. Verify checks both installed state and the approved version. This is conservative management, not an APT transaction or general dependency solver.

Systemd inspection uses captured `systemctl show` fields. Enable/disable and start/stop are issued only when explicitly declared and drifting; the CLI never invents a restart or stop. Missing/masked/transitional units and unsupported enablement states are errors. Verification rereads actual state. A failed second service command can leave a partial first change; the observed state and error stay in the record. No service rollback is claimed.

File access walks directory components using `openat`/`O_NOFOLLOW`, holds directory descriptors, and rejects symlinks, hard links, nonregular files and special permission bits. Existing bytes are backed up using exclusive creation, file sync and directory sync before replacement. Backups live in private `.infraops-backups/NAME.OPERATION_ID.bak` with no overwrite, including on collisions. Replacement is a synced same-directory temp file plus rename; ordinary mode/owner/group are retained (new files use 0600). Immediate checksum verification failure attempts to restore the previous bytes or remove a newly created file and records rollback outcome. ACLs/xattrs/security labels and adversarial root writers are outside this guarantee; see `LIMITATIONS.md`.

Verification and post-health use fresh bounded contexts after any attempted mutation, even if the initiating context was cancelled. A command can fail after a change happened: `changes_applied` counts changes actually verified in the desired state, while failure status/count still reports the command failure. Counts can therefore overlap. The existing exporter collection code supplies post-health and configured service/threshold evaluation, without needing an HTTP server or Prometheus. `--monitoring-config` selects its YAML. A failed health collection is an operation error; a successful but unhealthy observation is reported as `healthy=false` without undoing verified configuration. Planning has no monitoring dependency.

## Audit and operational boundaries

Record fields include operation ID, node/OS/mode/simulation, UTC timestamps, approval, per-resource desired/previous/observed state, plan/version, captured command executable/argument/exit metadata, execution/verification/error, backup/rollback, summary and post-health. File contents and raw subprocess stdout/stderr are excluded, including raw APT parse errors. The executor still captures output in memory for parsing; operators diagnose failures by the recorded command/exit code and read-only inspection, not unredacted audit logs.

`configuration.Store` reuses Phase 2 atomic JSON persistence and ID validation in a separate directory, preserving patch record schemas. Defaults are directories 0700/files 0600; existing audit directories must be trusted and access-controlled. Apply acquires both its own nonblocking audit lock and the shared configured Phase 2 patch application lock. This coordinates this CLI, not every OS tool. APT's native locks still apply.

History survives restarts; simulation resource state does not. There is no automatic audit/backup retention, encryption, tamper resistance, crash reconciliation or cross-resource rollback. A filesystem failure after a change cannot be repaired merely by logging; it is returned to the caller. Interrupted `running`/`applying` records require manual state inspection. Do not edit desired files or race other administrators during an approved operation. Never use this subsystem for secrets or sensitive system files. No automatic reboot is performed.

See `PHASE_4_WALKTHROUGH.md` for actual read-only Linux and simulated applications, and `PHASE_4_TEST_REPORT.md` for the exact verification status.
