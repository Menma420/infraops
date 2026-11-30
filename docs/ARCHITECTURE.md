# Architecture

`cmd/infraops` is the entry point. `internal/cli` owns Cobra wiring and presentation. `internal/config` validates runtime configuration, while `internal/inventory` validates node metadata. Business code depends on the small `health.Collector` interface. `internal/adapters/linux` collects local host metrics; `internal/adapters/simulation` provides deterministic responses for tests and demonstrations. `internal/networking` contains context-aware DNS and TCP operations.

The current command model is intentionally local: an inventory node identifies a target, but Phase 1 does not pretend to perform remote execution. A future remote adapter can implement the same interfaces and be selected explicitly by mode. There is no silent fallback from live to simulation.
