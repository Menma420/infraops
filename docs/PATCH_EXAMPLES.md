# Phase 2 CLI examples

Captured on November 30, 2026 on Pop!_OS 22.04 with APT 2.4.14. Operation IDs and timestamps change each run. Live examples used only APT simulation; no real installation or reboot was executed.

## Linux discovery and dry-run

Run from the repository root:

```bash
./bin/infraops --config configs/patching.yaml patch check --node linux-01
./bin/infraops --config configs/patching.yaml patch plan --node linux-01
```

Actual discovery output (middle package rows omitted):

```text
operation=a5739428c85b14c376934e89e44106d4 node=linux-01 mode=linux simulated=false action=check status=succeeded stage=completed
  bsdutils 1:2.37.2-4ubuntu3.4 -> 1:2.37.2-4ubuntu3.6 security=yes
  coreutils 8.32-4.1ubuntu1.2 -> 8.32-4.1ubuntu1.4 security=yes
  diffutils 1:3.8-0ubuntu2 -> 1:3.8-0ubuntu2.1 security=yes
  ...
selected=510 updated=0 reboot_required=false
```

The successful plan includes discovery followed by a second, version-pinned APT simulation. Its actual output (middle package rows omitted) was:

```text
operation=426d4a8152308d24f5609903892032f7 node=linux-01 mode=linux simulated=false action=plan status=succeeded stage=completed
  bsdutils 1:2.37.2-4ubuntu3.4 -> 1:2.37.2-4ubuntu3.6 security=yes
  coreutils 8.32-4.1ubuntu1.2 -> 8.32-4.1ubuntu1.4 security=yes
  diffutils 1:3.8-0ubuntu2 -> 1:3.8-0ubuntu2.1 security=yes
  ...
selected=510 updated=0 reboot_required=false
```

`--format json` retains full raw stdout/stderr and exit codes in `discovery.commands` and `plan.commands`. Discovery/plan results write audit JSON but do not modify package state. No repository cache refresh is performed.

## Simulation discovery and planning

```bash
./bin/infraops patch plan --node windows-sim-01
```

```text
operation=537f8c2d04f5aec7fc42966338f11ceb node=windows-sim-01 mode=simulation simulated=true action=plan status=succeeded stage=completed
  SIM-KB500001 1.0 -> 1.1 security=yes
  SIM-LabTools 2.0 -> 2.1 security=unknown
selected=2 updated=0 reboot_required=false
```

```bash
./bin/infraops patch check --node lab-sim-01 --scenario no-updates
```

```text
operation=890fd4a88b33750fda2397ca33eca1bb node=lab-sim-01 mode=simulation simulated=true action=check status=no_updates stage=completed
selected=0 updated=0 reboot_required=false
```

## Simulated application

This was run in a terminal and approved with `apply windows-sim-01`:

```bash
./bin/infraops patch apply --node windows-sim-01 --apply
```

```text
SIMULATION: no OS commands will be executed.
Install the displayed updates? Type "apply windows-sim-01": apply windows-sim-01
operation=f2325bb1f830a7d25d3b68580538f57a node=windows-sim-01 mode=simulation simulated=true action=apply status=succeeded stage=completed
  SIM-KB500001 1.0 -> 1.1 security=yes
  SIM-LabTools 2.0 -> 2.1 security=unknown
selected=2 updated=2 reboot_required=true
```

The failure scenario was approved with `apply lab-sim-01` and returned exit 1:

```bash
./bin/infraops patch apply --node lab-sim-01 --apply --scenario failure
```

```text
operation=91a61c40585a4d91db8657f9807935b4 node=lab-sim-01 mode=simulation simulated=true action=apply status=failed stage=execution
  SIM-KB500001 1.0 -> 1.1 security=yes
  SIM-LabTools 2.0 -> 2.1 security=unknown
selected=2 updated=1 reboot_required=true
error: node lab-sim-01, stage execution: SIMULATED installation failure after first update
```

Simulation state lasts for one workflow invocation. Every new check starts from the same deterministic fixtures; history persists the observation of each completed invocation. These are not observations from a real Windows machine.

## History

```bash
./bin/infraops patch history --node windows-sim-01
./bin/infraops patch history --node windows-sim-01 --format json
```

History shows both the earlier plan and simulated apply under their original operation IDs. JSON additionally includes approval, pre/post health and exact package versions. Local files are stored in the git-ignored `patch-history/` directory. History does not run package-manager commands.

Actual history output:

```text
operation=537f8c2d04f5aec7fc42966338f11ceb node=windows-sim-01 mode=simulation simulated=true action=plan status=succeeded stage=completed
  SIM-KB500001 1.0 -> 1.1 security=yes
  SIM-LabTools 2.0 -> 2.1 security=unknown
selected=2 updated=0 reboot_required=false
operation=f2325bb1f830a7d25d3b68580538f57a node=windows-sim-01 mode=simulation simulated=true action=apply status=succeeded stage=completed
  SIM-KB500001 1.0 -> 1.1 security=yes
  SIM-LabTools 2.0 -> 2.1 security=unknown
selected=2 updated=2 reboot_required=true
```

## Development findings

The first live check hit the original five-second timeout and was saved as `failed` with `context deadline exceeded`. With `configs/patching.yaml` (two minutes), a dependency annotation in APT output exposed a parser gap; that failed safely and preserved partial discovery. The parser was fixed with a regression test, after which the real 510-package plan succeeded. These failed attempts remain in local audit history; no installations occurred.
