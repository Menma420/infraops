# Decisions

- YAML is used for human-maintained configuration and inventory.
- Contexts and bounded configuration timeouts are used at operation boundaries.
- Simulation is an explicit mode and marks every result as simulated.
- The Phase 1 CLI reports per-node collection failures instead of aborting the entire `--all` run.
- Phase 2 requires both an explicit `--apply` flag and an interactive exact-node confirmation, including simulations. No unattended bypass is exposed.
- Live patching is local APT only. Removal/new-dependency plans and changed candidate versions are refused; security metadata is nullable rather than inferred from package names.
- Patch audit storage uses private JSON files and atomic replacement. Save failure before installation blocks execution; final save failure is returned even if package updates succeeded.
- `golang.org/x/term` provides reliable terminal detection; `golang.org/x/sys` is its indirect dependency. No new service or database is introduced.
