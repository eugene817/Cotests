# Judge: Isolation Research & Experiment Plan

Working notes for the research component of the thesis. Current repository status:
Cotests does not implement an evaluation engine yet; `internal/judge` provides only
the interface and a `Noop` placeholder. Saved submissions remain in the
`saved_not_judged` state. None of the runtime candidates below has been selected or
verified in this project yet.

## Objectives & Research Questions

Select a defensible isolation boundary for executing untrusted user code and measure
its performance cost for a contest judging system. Compare against the earlier
*GeneralCodeAnalyzer* architecture, which created and destroyed a fresh container
for every single run.

1. What security boundaries do different runtime configurations enforce, and what
   remains exposed to an attacker on a user program bug or component vulnerability?
2. Does reusing an execution environment introduce cross-submission state leakage
   risks between participants, and what is the cost of reliably resetting state?
3. What are the latency, throughput, and resource overhead for cold-start vs pooled
   execution? What is the performance cost of stronger isolation layers?
4. Which resource limits and time/memory measurements work accurately for short-lived
   processes, child process trees, and different programming languages?

The presentation hypothesis regarding a pool of long-lived containers is a candidate
to test, not a finalized decision. Claims such as "1 ms reset" and the sufficiency of
`rusage` are unverified; per-process limits and measurements may miss child processes
and cgroup-level memory usage.

## Threat Model

- **Untrusted participant:** controls source code, stdout/stderr, and runtime
  behavior within language capabilities; code may spawn child processes and consume
  CPU, memory, disk, or file descriptors.
- **Protected assets:** host and worker nodes, secrets and network, hidden tests
  and custom checkers, other participants' submissions/data, result integrity, and
  system availability.
- **Boundaries:** process $\to$ sandbox $\to$ worker/host; adjacent runs in a pool;
  submission $\to$ checker and hidden tests; compilation $\to$ execution. Compilers
  also process untrusted input and require dedicated isolation.
- **Attack scenarios:** container/sandbox escape via kernel or runtime vulnerability
  or misconfiguration, data exfiltration, verdict tampering, resource exhaustion (DoS),
  and leftover processes/files/IPC state across pooled runs.
- In particular, running untrusted participant code and a custom checker inside the
  same environment may expose the checker or expected outputs. Their trust boundary
  must be explicitly separated before implementing custom checkers.

## Candidates to Compare

| Candidate | Isolation Layer | Host Attack Surface | Pros | Risks & Limitations |
| --- | --- | --- | --- | --- |
| **Linux OCI (ephemeral)** | Namespaces, cgroups v2, seccomp, AppArmor/SELinux, rootless userns | Shared Linux kernel (~300+ syscalls without strict seccomp) | Standard OCI tooling, clean state per run | High cold-start latency per run; shares host kernel |
| **Pooled OCI (Cotests hypothesis)** | Same namespaces, container reused across runs | Shared host kernel + residual state across runs | Minimal startup overhead | Risk of surviving child processes, `/dev/shm`, `/tmp`, or IPC leaks; requires `cgroup.kill` |
| **gVisor (`runsc`)** | User-space kernel (Sentry) intercepting syscalls | Greatly reduced host syscall subset | Strong kernel isolation without full VM overhead | Syscall/I/O overhead; incomplete POSIX edge-case compatibility |
| **MicroVM (Firecracker)** | Hardware virtualization (KVM), dedicated guest kernel | VMM, virtio devices, KVM ioctl interface | Strongest isolation: host kernel hidden | Requires bare-metal Linux with `/dev/kvm`; guest image/boot management overhead |

These are candidates, not a security ranking. Record exact runtime versions, Linux
kernel version, base images, privilege flags, network/mount settings, and limits for
each candidate. Note that Docker on macOS runs inside a Linux VM (e.g., OrbStack /
Docker Desktop), which distorts latency and hides native cgroup behavior — final
thesis benchmarks must run on a real Linux host.

## Attack Vectors & Container Escape Analysis

The vulnerability analysis covers four primary attack surfaces:

### 1. Linux Kernel Exploits & OCI Runtime Escapes
- **Mechanism:** In standard OCI containers (`runc`), the kernel is shared with the host. A kernel syscall bug or runtime file-descriptor leak can yield host root access.
- **Representative CVEs & classes to track:**
  - *Kernel memory/privilege bugs:* Dirty COW (CVE-2016-5195), Dirty Pipe (CVE-2022-0847).
  - *OCI runtime escapes:* CVE-2019-5736 (`runc` binary overwrite via `/proc/self/exe`), CVE-2024-21626 (Leaky Vessels — working directory escape via leaked file descriptors).
  - *High-risk kernel subsystems:* `io_uring`, `bpf`, `userfaultfd`, `keyctl`.
- **Mitigations:**
  - Strict seccomp allowlist blocking `clone(CLONE_NEWUSER)` inside the sandbox, `bpf`, `io_uring`, `ptrace`, and `kexec_load`.
  - `--cap-drop=ALL`, `--security-opt=no-new-privileges`, `--network=none`, rootless / user namespaces.
  - Comparison point: gVisor intercepts syscalls in Sentry (mitigating host kernel CVEs); Firecracker isolates them inside an independent guest kernel.

### 2. Filesystem Misconfigurations & Data Leaks
- **Mechanism:** Unsafe host mounts, symlink traversal, or unbounded `tmpfs` usage compromise host integrity or availability.
- **Vectors:**
  - Exposing `/var/run/docker.sock`, writable `/proc` or `/sys` paths.
  - Symlink traversal when staging submissions or test artifacts.
  - Unbounded `tmpfs`: files written to `tmpfs` count toward cgroup memory and can trigger false OOMs or exhaust host RAM if `size=` is omitted.
- **Mitigations:**
  - Read-only root filesystem (`--read-only`).
  - Dedicated `tmpfs` workspace with an explicit size cap (e.g., `size=64M,noexec` for execution where applicable).
  - Zero host socket or secret mounts.

### 3. Resource Exhaustion (DoS) & Surviving Process Leaks
- **Mechanism:** Untrusted code attempts to starve the worker or leave a background process alive across pooled runs.
- **Vectors:**
  - Fork bombs (`while(1) fork()`) exhausting PID tables.
  - Reparented child processes: killing only the main PID (`kill -9`) allows background children to reparent to container PID 1 and persist into the next run.
  - Limitations of `rusage`: `wait4` reports `ru_maxrss` only for a single terminated process, missing child trees and `tmpfs`/page-cache pressure.
- **Mitigations:**
  - cgroups v2 `pids.max` (e.g., 32–64).
  - cgroups v2 `memory.max` + `memory.swap.max=0`.
  - Termination via `cgroup.kill` (atomic kill of the entire cgroup, never single-PID kill).
  - Peak memory measurement via cgroups v2 `memory.peak` and `memory.events` (`oom_kill`), compared against `rusage`.

### 4. Submission vs. Checker & Hidden Test Isolation
- **Mechanism:** Running user code and a custom checker in the same environment/UID risks allowing the submission to inspect `/proc/<pid>/mem`, read hidden `.out` files, or tamper with verdict generation.
- **Design requirement:**
  - User code must never have read access to hidden tests or checker binaries.
  - Execution and checking must be strictly separated:
    1. Run the submission under an isolated unprivileged UID with bounded stdout/stderr capture.
    2. Terminate the entire process group (`cgroup.kill`) and seal outputs.
    3. Run the checker (native Go diff or isolated custom checker) in a separate stage against the captured output and hidden `.out` file.

## Vulnerability & Advisory Registry

Track official advisories and CVE/NVD records for the kernel, container runtime,
OCI runtime, sandbox/VMM, and base images using the following fields:

| Field | Details to record |
| --- | --- |
| ID & Source | CVE/advisory ID, primary link, access date |
| Component | Affected and patched versions, configuration |
| Preconditions | Required privileges, exposed interfaces, flags |
| Impact | Violated boundary and accessible data/resources |
| Applicability | Whether it applies to Cotests' target setup and why |
| Mitigation | Patch, flag, seccomp/LSM rule, residual risk |
| Verification | Not tested / reproduced on testbench / N/A; artifact link |

Never generalize a flaw in one version to an entire technology class. Also log
misconfigurations that lack a CVE ID. Run reproducible PoC checks only in an isolated
testbench without production data or secrets.

Primary reference sources:
- [NIST NVD](https://nvd.nist.gov/) and [CVE](https://www.cve.org/)
- [Linux kernel CVE](https://docs.kernel.org/process/cve.html) and [cgroup v2 docs](https://docs.kernel.org/admin-guide/cgroup-v2.html)
- [Docker Engine security](https://docs.docker.com/engine/security/) and [rootless mode](https://docs.docker.com/engine/security/rootless/)
- [gVisor security model](https://gvisor.dev/docs/architecture_guide/security/)
- [Firecracker design](https://github.com/firecracker-microvm/firecracker/blob/main/docs/design.md) and security documentation

## Experiment Plan

1. **Document the testbench:** CPU, RAM, OS, Linux kernel version, virtualization
   layer, container runtime, images, limits, and background load.
2. **Prepare standardized workloads:** fast valid program, TLE (CPU loop), MLE
   (memory allocation), fork bomb, output flood, leftover-file probe, and cross-run
   state inspection probe. Measure compilation separately from execution.
3. **Measure lifecycle phases:** container/VM creation and teardown, execution in a
   prepared environment, end-to-end job latency, and reset/replacement cost.
4. **Run repeated trials:** cold and warm runs across multiple concurrency levels;
   record raw data, median, p95, variance, error counts, and total duration.
5. **Collect kernel metrics:** throughput, CPU time vs wall-clock, peak memory
   (`memory.peak` vs `rusage`), and cgroup OOM events; verify child-process handling
   and distinguish TLE from OOM and runtime errors.
6. **Verify isolation boundaries:** test cross-run state leakage and worker crash
   recovery. Clearing `/tmp` alone does not prove state cleanliness.
7. **Compare with baseline:** contrast results with the single-use container approach
   from *GeneralCodeAnalyzer* under reproducible conditions, noting hardware/OS
   differences explicitly.

Do not use source-upload storage benchmarks (`tests/submission/benchmark_test.go`)
as judge execution benchmarks.

## Upcoming Milestones (after cleanup & frontend)

- [ ] Agree on threat model, Linux testbench, candidates, and criteria with the professor.
- [ ] Standalone single-program sandbox prototype: input/output contract, limits,
      metrics, and tests (decoupled from web submissions).
- [ ] Ephemeral container baseline benchmark.
- [ ] Pooled container prototype with state-reset verification.
- [ ] Alternative isolation evaluation (gVisor / Firecracker) and documented decision.
- [ ] Integrate worker queue, verdict storage, native/custom checkers, and rejudge
      policy into the web backend.

## Experiment & Finding Log

No entries recorded yet. Use the following card format for each new entry:

```markdown
### [EXP-01 / SEC-01] Experiment or Vulnerability Analysis Title
- **Date & Platform:** YYYY-MM-DD, testbench (Linux kernel X.Y, CPU, RAM, OCI runtime / gVisor / Firecracker).
- **Hypothesis / Question:** Specific behavior or risk being evaluated (e.g., surviving child process in a pooled container).
- **Isolation Config:** rootless/userns, seccomp profile, capabilities, network, cgroups v2 (`pids.max`, `memory.max`).
- **Methodology / PoC:** Test code, iteration count, and measurement tools (wall-clock, `memory.peak`, `rusage`).
- **Results:** Median, p95, peak memory, process status, observed leakage/mitigation.
- **Limitations:** Constraints of the test environment (e.g., VM vs bare-metal Linux).
- **Conclusion for Cotests:** Decision or required configuration change.
```
