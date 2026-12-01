# Phase 3.1: sampled Linux CPU utilization

## What changed

The old Linux health adapter read one aggregate `cpu` line from `/proc/stat`, summed every counter (including guest counters), treated only `idle` as idle, and returned `(total - idle) * 100 / total`. That was a cumulative ratio since boot, not sampled utilization. It also double-counted guest accounting and counted iowait as busy.

The adapter now reads the aggregate line twice within **each** health collection, with a context-aware, nominal 250ms wait between reads. This keeps the existing health interface and supports periodic monitoring, one-shot CLI checks and patch pre/post-health. No shared baseline, new dependency, CPU-load generator or simulation fallback is introduced. Simulation retains its explicitly labelled deterministic values.

## Calculation, line by line

For each validated aggregate reading:

```text
total = user + nice + system + idle + iowait + irq + softirq + steal
idle = idle_counter + iowait
total_delta = second.total - first.total
idle_delta = second.idle - first.idle
busy_delta = total_delta - idle_delta
utilization_percent = float64(busy_delta) / float64(total_delta) * 100
```

1. Sum the first eight counters, rejecting unsigned integer parsing errors or overflow. Do not add `guest` or `guest_nice`: Linux already includes them in `user` and `nice`. `steal` counts as non-idle under this convention.
2. Combine idle and iowait. This deliberately treats time waiting for I/O as idle, not CPU execution. These terms are a subset of the already overflow-checked total.
3. Subtract the two total counters, **after** rejecting changed field layouts or any decreasing counter. The result is aggregate CPU ticks elapsed during the sample window.
4. Subtract the two combined idle counters, under the same validation. This gives idle ticks within that window.
5. Reject zero total delta and idle delta greater than total delta before subtracting. A fully idle interval with positive total delta is a valid 0%; an unchanged pair is unavailable, not 0%.
6. Convert before division and multiply by 100. The result is a 0..100 aggregate utilization percentage, not a per-core sum. USER_HZ and processor count need no separate division because both numerator and denominator use the same aggregate tick units. For total delta 100 and idle delta 60, the result is 40%.

Implementation: `internal/adapters/linux/cpu.go`; integration: `internal/adapters/linux/health.go`. The Prometheus name `infraops_node_cpu_usage_percent` is retained because new successful live observations genuinely represent interval utilization. Its HELP text, alert description and dashboard scope note now explain the semantics.

## Unavailable observations and recovery

- The first reading is only a baseline. Even the first invocation waits for a valid second reading; it never publishes a warm-up or inherited cumulative percentage.
- Missing/unreadable `/proc/stat`, a malformed aggregate line, fewer than eight or more than ten counters, negative/overflowing values, layout changes, decreasing counters and zero total delta fail the measurement. Eight mandatory fields with optional guest/guest_nice are supported.
- All present counters are checked for decreases, including guest and iowait. Linux explicitly documents that iowait may decrease; this implementation conservatively rejects that pair rather than clamping it.
- The wait observes cancellation/deadlines, and context is checked around both reads and before successful health return. CPU errors retain their wrapped cause and node-specific unavailable result with a nil CPU pointer (JSON `null`).
- A failed pair is discarded. The next invocation reads a fresh pair and may recover; there is no old baseline to poison recovery and no cumulative or simulated fallback.
- The existing exporter policy remains all-or-nothing for a node: CPU failure suppresses its resource/service series, sets collection success/health to 0 and retains its previous last-success timestamp. Other nodes remain independent; simulation identity stays explicit.

## Tests

`internal/adapters/linux/cpu_test.go` uses controlled counters and injected read/wait functions, not actual machine load or elapsed-time assertions. Coverage includes 0/40/50/75/100% calculations, iowait/steal accounting, guest exclusion, malformed/overflowing input, insufficient history, gated first invocation, zero delta, counter resets/decreases, changed layouts, read failures, deadlines/cancellation and recovery with a fresh pair. Temp `/proc` fixtures exercise file parsing and health integration. Concurrent calls share no mutable baseline.

The existing monitoring tests cover suppression of stale resource series, unchanged last-success timestamps, independent node outcomes, accurate simulation labels, cancellation, deadlines, non-overlapping cycles, HTTP serving and graceful shutdown. Verification commands and actual results are recorded in `PHASE_3_TEST_REPORT.md` under Phase 3.1.

## Limitations and deployment boundary

- The window is nominally 250ms, not the configured 15s collection cadence. Scheduling and file reads can lengthen it; bursts between windows are missed. Kernel tick resolution limits precision. No per-process, per-core or full-cadence average is claimed.
- Live one-shot and patch health checks also incur sampling latency. A collection timeout shorter than the window normally fails rather than returning fabricated data. Synchronous kernel file reads cannot be forcibly interrupted by a Go context.
- CPU hotplug or kernel accounting changes may cause a rejected pair; conservative rejection also suppresses other node resources under existing exporter semantics.
- This remains local Linux host collection, not remote or Windows live monitoring. Container `/proc` semantics are not evidence of host CPU utilization; use the documented host-run workflow.
- Restart existing exporter processes after rebuilding to deploy the new code. Old Prometheus samples are neither rewritten nor deleted and retain cumulative semantics under the same name. Compare sampled utilization only in post-deployment time ranges. No hot reload or historical data migration is implemented.

## Accounting references

The [Linux proc filesystem documentation](https://docs.kernel.org/filesystems/proc.html) defines aggregate counters and warns about iowait reliability/decreases. Linux's [CPU accounting implementation](https://github.com/torvalds/linux/blob/master/kernel/sched/cputime.c), specifically `account_guest_time`, accounts guest time in user/nice as well as the guest counters. These support the documented no-double-counting convention; they do not eliminate the sampling limitations above.
