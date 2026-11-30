# Decisions

- YAML is used for human-maintained configuration and inventory.
- Contexts and bounded configuration timeouts are used at operation boundaries.
- Simulation is an explicit mode and marks every result as simulated.
- The Phase 1 CLI reports per-node collection failures instead of aborting the entire `--all` run.
