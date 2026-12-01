# Limitations

- Phase 1 health collection is local-only; inventory does not establish SSH, WinRM, or PowerShell sessions.
- Linux service availability is not yet collected. A service adapter will be added with explicit systemd/platform checks.
- Phase 2 supports conservative local APT upgrades and deterministic Windows/lab patch simulations. Windows live patching, remote execution, incident persistence, reporting, monitoring containers, identity workflows, Ansible, and CI are not implemented.
- CPU usage is a point-in-time calculation from cumulative `/proc/stat` counters, so it is an approximation rather than a sampled interval.
- Windows inventory entries use explicitly labelled simulations and are never presented as live Windows observations.
- APT discovery uses existing cached metadata, excludes held-back updates, and does not refresh repositories. New package dependencies, removals, distribution upgrades, and changed plans are refused. Security labels depend on recognized candidate origin metadata; unknown is not non-security.
- There is no transaction spanning the recheck and installation; other package tools can still change host state. APT's locks and exact candidate version pins provide additional protection, but maintainer scripts can modify the host and no rollback is implemented.
- An APT timeout/cancellation may leave packages partially configured. Verified updates, post-health and reboot state are captured on a fresh bounded context, and operators must inspect/recover dpkg manually when necessary.
- Audit files are local and mutable with no retention policy or output size cap. A crash may leave a running record. A final storage failure cannot undo a package installation; the CLI returns the persistence error.
- Live installation has not been performed during development. Tests use fake commands and simulations; real host checks use APT simulation only.
