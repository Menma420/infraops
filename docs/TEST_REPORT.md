# Phase 2 verification

Verified on November 30, 2026 in `/home/menma/Downloads/Infraops` on Pop!_OS 22.04 (APT 2.4.14), using Go 1.27.4 from `/usr/local/go/bin`. The module requires Go 1.22 or later.

The default shell selected `/usr/bin/go` 1.18.1. The initial `go mod tidy` failed with `maximum version supported by tidy is 1.18`; it did not run subsequent formatting/tests in that command. Selecting the already installed newer toolchain resolved this:

```bash
export PATH=/usr/local/go/bin:$PATH
go mod tidy
gofmt -w internal/patching internal/adapters/linux/patch.go internal/adapters/linux/patch_test.go internal/adapters/simulation/patch.go internal/adapters/simulation/patch_test.go internal/cli/patch.go internal/cli/patch_test.go internal/config/config.go internal/cli/root.go
go test ./...
go vet ./...
go build -o bin/infraops ./cmd/infraops
git diff --check
```

Final outcomes: every command above exited 0. The final full suite passed for Linux adapters, simulation adapters, CLI, health, inventory, networking, and patching. Entry point/config packages have no dedicated tests. Vet/build/gofmt produced no diagnostics. Binary output is `bin/infraops`.

## Test coverage

Linux APT tests inject an ordered fake executor and temporary OS/reboot fixtures. They never invoke APT, dpkg or privileged operations. Coverage includes empty/available discovery, installed/candidate versions, Ubuntu/Debian security origin metadata and unknown sources, dependency-annotated APT output, removals/new dependencies/malformed plan refusal, exact version pins, changed plans, success, partially successful failure, permission rejection, command errors/deadlines/cancellation, reboot detection, unsupported OS and empty plans.

Executor tests run only a harmless Go test helper process to verify stdout/stderr, exit status, missing executable and permission errors, actual timeout and cancellation. They do not modify package state.

Workflow tests cover pre/post health, all three simulation scenarios, approval prerequisites and rejection, cancellation before application, preservation of partial updates and reboot state, node/stage errors, JSON persistence, audit failures before execution, history filtering, invalid IDs and concurrent application locks. CLI tests cover local target enforcement, correct adapter identity, missing --apply, refusal of stream/piped approval, and machine-readable JSON even when the command fails.

An initial new CLI test failed because Cobra printed usage after a JSON failure record. The patch subcommands now suppress that usage, and the regression test passes.

## Runtime checks

- Live `patch check` initially timed out at the original configured five seconds (exit 1). It retained the failed command in local audit JSON. The dedicated `configs/patching.yaml` sets an explicit two-minute timeout.
- The first longer live attempt safely rejected an APT dependency annotation. A parser fix and regression test were added.
- After the fix, `patch plan --node linux-01` with the patch config exited 0: 510 selected eligible upgrades, zero installed, reboot flag false. Both discovery and exact version-pinned planning used `--simulate`.
- Windows simulation plan exited 0; terminal-confirmed simulation application exited 0 with two simulated updates and reboot required.
- Terminal-confirmed lab failure simulation exited 1 as intended, preserving one simulated update, post-health, error details and reboot required.
- Simulation no-updates check exited 0.
- `patch history --node windows-sim-01` exited 0 and displayed the stored plan and successful simulated apply with their original operation IDs.

These checks are operational evidence, not Windows integration or a live installation test. No real patch installation, apt repository refresh, privilege escalation or reboot was executed. Read-only commands write only InfraOps audit files. Sample output is in `PATCH_EXAMPLES.md`.

## Files changed

Modified:

- `.gitignore`
- `README.md`
- `configs/infraops.yaml`
- `docs/ARCHITECTURE.md`
- `docs/DECISIONS.md`
- `docs/LIMITATIONS.md`
- `go.mod`
- `go.sum`
- `internal/cli/root.go` (command registration only)
- `internal/config/config.go` (audit path default/validation)

Added:

- `configs/patching.yaml`
- `docs/PATCH_EXAMPLES.md`
- `docs/TEST_REPORT.md`
- `internal/adapters/linux/patch.go`
- `internal/adapters/linux/patch_test.go`
- `internal/adapters/simulation/patch.go`
- `internal/adapters/simulation/patch_test.go`
- `internal/cli/patch.go`
- `internal/cli/patch_test.go`
- `internal/patching/patching.go`
- `internal/patching/executor.go`
- `internal/patching/executor_test.go`
- `internal/patching/process_linux.go`
- `internal/patching/store.go`
- `internal/patching/workflow.go`
- `internal/patching/workflow_test.go`

Dependencies added: `golang.org/x/term v0.28.0` for real terminal detection; indirect `golang.org/x/sys v0.29.0`. The existing module name and Phase 1 interfaces/behavior are retained. Audit JSON and compiled binaries are ignored by Git. Phase 2 changes are local until explicitly committed/pushed.
