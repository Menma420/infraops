# Phase 4 test report

Verified December 1, 2026 in `/home/menma/Downloads/Infraops`, using Go 1.27.4 from `/usr/local/go/bin` (module minimum remains Go 1.22). Existing uncommitted Phase 3/3.1 files and the user's ZIP were preserved. No commits/pushes or Phase 5 work were performed.

## Required commands: actual final results

With `export PATH=/usr/local/go/bin:$PATH`, all of these final commands exited **0**:

```bash
gofmt -w internal/configuration internal/adapters/linux/configuration.go internal/adapters/linux/configuration_test.go internal/adapters/linux/patch.go internal/adapters/simulation/configuration.go internal/adapters/simulation/configuration_test.go internal/cli/configuration.go internal/cli/configuration_test.go internal/cli/root.go internal/config/config.go internal/patching/store.go
go test ./...
go test -race ./...
go vet ./...
go build ./...
go build -o bin/infraops ./cmd/infraops
go build -o bin/infraops-exporter ./cmd/infraops-exporter
git diff --check
```

Both normal and race suites passed for Linux adapters, simulation adapters, CLI, configuration management, health, inventory, monitoring, networking and patching. Entry points and the base runtime-config package have no dedicated test files. Vet, builds, formatting and whitespace checks emitted no diagnostics on the successful final runs.

An additional `go test -cover ./internal/configuration ./internal/adapters/linux ./internal/adapters/simulation ./internal/cli` exited 0. Statement coverage was configuration **86.3%**, Linux adapters **80.4%**, simulation adapters **84.1%**, CLI **50.1%**. These are package-wide numbers, not a claim of complete safety verification.

### Earlier environment failures (not counted as passes)

- The first test attempt exited 1 because the Go build cache was mounted read-only. After filesystem access was granted, normal sandboxed full runs still exited 1 because existing monitoring/CLI tests could not bind loopback test sockets (`operation not permitted`). The complete suite passed when run with the needed local test-socket access; no tests were disabled or skipped to hide that failure.
- A binary build into ignored `bin/` was blocked by the sandbox's read-only mount. A formatter run also exited 2 when its temporary-file replacements were blocked. Both commands were rerun with appropriate filesystem access and exited 0. These were environment failures, not successful verification commands.

## Automated Phase 4 coverage

- Strict valid/invalid YAML, unknown fields, multiple documents, duplicate YAML keys, version validation, empty resources, unknown/duplicate targets/resources, bare/suffixed duplicate service names, invalid names/states, incompatible inventory modes, remote live targets, sensitive/traversal/nested/key paths, oversized content and checksum mismatch.
- Inventory/global mode fallback, explicit Linux/simulation identification, and no live-to-simulation fallback.
- Fully compliant state, missing packages, incorrect service/file state, multiple resource drift and read-only inspect/plan. Fake state is checked unchanged after planning; post-apply replanning verifies compliance.
- Missing-package inspection distinguishes exact dpkg absence from permission/database/transitional errors. APT installation parsing reuses the old parser without enabling installations in Phase 2. Tests reject dependencies, removals, upgrades, invalid output and changed candidates.
- Safe captured command arguments, exit/error metadata, explicit privilege failure, service enable/start and disable/stop sequencing, invalid/missing/transitional units and unreadable system bus. No real administrative commands execute in these tests.
- Mandatory `--apply`, declined/missing approval, string-reader and actual OS-pipe rejection for live confirmation; explicit simulation-only authorization semantics.
- Deadline/cancellation, state recheck after approval, partial execution, installed-version verification, independent post-mutation verification/health after initiating-context cancellation, unhealthy health reporting, post-health failure and failed final audit persistence.
- Private temporary-file backup creation, preserved ordinary permissions, exclusive backup collisions without overwrite, content/checksum verification, changed-file rejection, rollback for existing/new files after injected verification failures, symlink/hard-link/special-path refusal and cancellation.
- Simulation success, partial failure, successful-execution/failed-verification scenarios, no executor usage and no fixture-state leakage between invocations.
- Successful/failed/partial/simulated records, persistence through a new store/CLI process, private file modes, invalid operation IDs, approval-save failure blocking mutation, shared Phase 2 application-lock contention and exclusion of file contents/raw command output from serialized records.

Mutation tests use fake executors/in-memory simulation or private `t.TempDir` trees. They do not install packages, start/stop/enable/disable host services or modify `/etc`.

## Actual Phase 4 CLI/runtime checks

A subprocess harness captured/asserted each CLI exit code and parsed every JSON response. All records used `/tmp/infraops-phase4-validation-9VVCpb` as an isolated audit directory:

- `config validate`: exit 0, version-1 sample accepted with three targets.
- `config inspect --node linux-01`: exit 0, curl installed at `7.81.0-1ubuntu1.21`, cron.service running/enabled, example file absent; inspected 3, compliant 2, drift 1, applied 0, simulated false.
- `config plan --node linux-01`: exit 0, one file change planned, applied 0. Parent existence and explicit approval remain apply prerequisites. No new-package install path was exercised on the host because curl was already installed.
- `config apply --node windows-sim-01` **without** `--apply`: expected/actual exit 1, approval false, inspected/applied 0; refusal persisted.
- `config apply --node windows-sim-01 --apply`: exit 0, three explicitly simulated changes independently verified; post-health healthy true. No Windows/Linux resources were modified.
- `config apply --node lab-sim-01 --apply --scenario failure`: expected/actual exit 1, first simulated package verified, second failed; applied 1, failed 1, verification_failed 1, post-health recorded.
- `config apply --node windows-sim-01 --apply --scenario verification-failure`: expected/actual exit 1, applied 0, failed 1, verification_failed 1; remaining resources not applied.
- `config history`: exit 0 from another CLI process, six completed records retained with original IDs and outcomes. All resource-level simulation flags matched their containing record.

Captured IDs/selected output and full commands appear in `PHASE_4_WALKTHROUGH.md`. No live configuration apply was attempted. File backup/rollback and package/service mutations have fake/temp-file verification, **not privileged host-apply verification**.

## Existing CLI and integration checks

All of these actual CLI commands exited **0**:

```bash
./bin/infraops inventory list
./bin/infraops health check --all --format json
./bin/infraops monitor check --node linux-01
./bin/infraops monitor status
./bin/infraops patch plan --node windows-sim-01 --format json
./bin/infraops patch check --node lab-sim-01 --scenario no-updates --format json
./bin/infraops config --help
./bin/infraops --config configs/patching.yaml patch plan --node linux-01 --format json
```

Health returned three observations. Immediate live monitoring succeeded with `simulated=false` and sampled CPU `6.0606060606060606`; this is an observed runtime value, not a deterministic CPU assertion. Simulation patch planning updated zero packages; no-updates simulation returned `no_updates`. The existing live Linux patch-plan regression check selected **520** updates and installed **0**; both captured APT commands contained `--simulate` and exited 0. It did not refresh repositories or change packages.

These official validators also ran and exited **0**:

```bash
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool check config monitoring/prometheus/prometheus.yml
work/phase3/tools/prometheus-3.5.0.linux-amd64/promtool test rules monitoring/prometheus/rules.test.yml
work/phase3/tools/alertmanager-0.28.1.linux-amd64/amtool check-config monitoring/alertmanager/alertmanager.yml
GRAFANA_ADMIN_PASSWORD=validation-only work/phase3/tools/compose -f docker-compose.yml config --quiet
```

Prometheus found seven valid rules and rule tests reported SUCCESS. Alertmanager accepted its route/local receiver. The Compose password above was validation-only, not a deployed credential.

### Integration check that did not pass

`python3 scripts/monitoring/verify-native.py` was actually attempted and exited **1**: `RuntimeError: port 9105 is in use; stop that stack before this test`. Its safety guard refused to disturb the user's existing exporter/stack; no verifier-owned service was launched. Therefore a full newly built Prometheus/Grafana/Alertmanager firing/recovery run is **not claimed for Phase 4**. Earlier Phase 3 integration evidence remains historical. Docker is unavailable, so container startup also was not executed. Neither condition was hidden by reporting config validation as runtime success.

## Complete Phase 4 changed-file inventory

Added:

- `internal/configuration/model.go`
- `internal/configuration/desired.go`
- `internal/configuration/desired_test.go`
- `internal/configuration/files.go`
- `internal/configuration/files_test.go`
- `internal/configuration/store.go`
- `internal/configuration/workflow.go`
- `internal/configuration/workflow_test.go`
- `internal/adapters/linux/configuration.go`
- `internal/adapters/linux/configuration_test.go`
- `internal/adapters/simulation/configuration.go`
- `internal/adapters/simulation/configuration_test.go`
- `internal/cli/configuration.go`
- `internal/cli/configuration_test.go`
- `configs/desired-state.yaml`
- `docs/CONFIGURATION.md`
- `docs/PHASE_4_WALKTHROUGH.md`
- `docs/PHASE_4_TEST_REPORT.md`

Modified:

- `.gitignore`: ignore default configuration history.
- `internal/config/config.go`: backward-compatible optional configuration-history path/default.
- `internal/cli/root.go`: register the config command without removing existing commands.
- `internal/adapters/linux/patch.go`: share APT parsing through an explicit opt-in new-install path; original patch parsing/validation behavior remains unchanged.
- `internal/patching/store.go`: share atomic JSON persistence without changing the existing typed patch record or public Save behavior.
- `go.mod`: existing `golang.org/x/sys v0.29.0` moves from indirect to direct for no-follow Linux filesystem APIs. No new module or version was added and Phase 4 did not alter `go.sum`.
- `README.md`
- `docs/ARCHITECTURE.md`
- `docs/DECISIONS.md`
- `docs/LIMITATIONS.md`

This is the Phase 4 inventory relative to the already dirty starting tree, not the full diff from HEAD (which also contains the user's earlier Phase 3/3.1 work). Compiled binaries and local audit records are ignored runtime artifacts. The user's ZIP was not changed.

## Outstanding limitations

No real Linux apply, remote execution or Windows live configuration was performed/claimed. No production safety certification is implied. File management has a fixed non-secret allowlist and does not manage ACLs/xattrs/security labels; dependencies, package/service rollback, transactional crash recovery, unattended live application, automatic reboot and distributed locking are unsupported. Audit/backup retention and access control are operator responsibilities. Full fresh monitoring integration remains blocked by occupied ports, and Docker container execution is unverified. All source changes remain local for review.
