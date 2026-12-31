# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# What machine this runs on, for the report header; included by benchmark.j
# and v5.j.

# cpuModel returns the CPU brand string. The OS-specific probing lives here
# in Jennifer, not the interpreter: `os` stays portable (it only exposes the
# stdlib `os.NCPU`), and this reads Linux's /proc/cpuinfo via `fs` when it is
# present. Off Linux (or if the field is absent) it returns "unknown".
func cpuModel() {
    def path as string init "/proc/cpuinfo";
    if (not fs.exists($path)) {
        return "unknown";
    }
    def lines as list of string init strings.split(fs.readString($path), "\n");
    for (def line in $lines) {
        if (strings.startsWith($line, "model name")) {
            def colon as int init strings.indexOf($line, ":");
            if ($colon >= 0) {
                return strings.trim($line[$colon + 1..]);
            }
        }
    }
    return "unknown";
}

# readFileOr returns a file's contents, or "" if it is missing or unreadable -
# a benchmark must not crash probing optional system files.
func readFileOr(path as string) {
    if (not fs.exists($path)) {
        return "";
    }
    def out as string init "";
    try {
        $out = fs.readString($path);
    } catch (e) {
        $out = "";
    }
    return $out;
}

# dmiHint returns the DMI product / vendor name when it looks virtual (QEMU,
# VMware, VirtualBox, Microsoft = Hyper-V, Xen, Amazon / Google cloud, ...),
# else "". Best-effort: some DMI fields need privilege.
func dmiHint() {
    def s as string init strings.trim(readFileOr("/sys/class/dmi/id/product_name"));
    if ($s == "") {
        $s = strings.trim(readFileOr("/sys/class/dmi/id/sys_vendor"));
    }
    def low as string init strings.lower($s);
    for (def mark in [
        "virtual",
        "vmware",
        "qemu",
        "kvm",
        "virtualbox",
        "microsoft",
        "xen",
        "amazon",
        "google",
        "bochs"
    ]) {
        if (strings.contains($low, $mark)) {
            return $s;
        }
    }
    return "";
}

# detectVirt reports whether the run is virtualized or containerized - which the
# CPU brand and os.NCPU do NOT reveal. A VM exposes the host CPU model and core
# count but schedules on virtual CPUs over a hypervisor; a container often runs
# on real cores but under a cgroup CPU cap. Either way the PARALLEL speedups
# below can be far from what the same silicon does bare-metal, so the numbers
# must be read with that in mind. Best-effort, Linux: the CPUID `hypervisor`
# flag (any hypervisor), the DMI platform name, and container hints.
func detectVirt() {
    def notes as list of string init [];
    def ci as string init readFileOr("/proc/cpuinfo");
    if (strings.contains($ci, " hypervisor ") or strings.contains($ci, " hypervisor\n")) {
        $notes[] = "hypervisor flag";
    }
    def dmi as string init dmiHint();
    if (not ($dmi == "")) {
        $notes[] = $dmi;
    }
    if (fs.exists("/.dockerenv")) {
        $notes[] = "docker";
    }
    def cg as string init readFileOr("/proc/1/cgroup");
    if (strings.contains($cg, "/docker") or strings.contains($cg, "lxc")) {
        $notes[] = "container cgroup";
    }
    if (len($notes) == 0) {
        return "bare metal (no VM / container hints)";
    }
    return "VIRTUALIZED - " + strings.join($notes, ", ");
}
