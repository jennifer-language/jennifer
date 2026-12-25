# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# mail_shared.inc.j - the connection helpers imap.j, pop.j, smtp.j and ldap.j
# share: the server address, the timeout option and closing a connection. This
# file is spliced into those modules via `include` and is not a standalone
# module: it declares no `use` or `import` of its own and relies on the
# including module's `math`, `net`, `strings` and `idna`, and on its
# `refuseOption(message)`, which throws the module's own error.

# DEFAULT_WAIT_MS is the wait a timeout option of 0 stands for.
def const DEFAULT_WAIT_MS as int init 30000;

# waitMs turns a `timeoutMs` option into net's deadline: 0 is the default,
# math.MAX_INT none (net's 0), a negative value is refused.
func waitMs(ms as int) as int {
    if ($ms < 0) {
        refuseOption("timeoutMs must be >= 0 (0 = the {DEFAULT_WAIT_MS} default, " +
            "math.MAX_INT = none), got {$ms}");
    }
    if ($ms == 0) {
        return DEFAULT_WAIT_MS;
    }
    if ($ms == math.MAX_INT) {
        return 0;
    }
    return $ms;
}

# bareHost is a host without the brackets an IPv6 literal may carry.
func bareHost(host as string) as string {
    if (strings.startsWith($host, "[") and strings.endsWith($host, "]")) {
        return $host[1..len($host) - 1];
    }
    return $host;
}

# hostPort builds net's "host:port" address.
func hostPort(host as string, port as int) as string {
    return wireHost($host) + ":{$port}";
}

# wireHost is a host in the form an address needs: an international name in its
# ASCII form, an IPv6 literal (bare or bracketed) in brackets. An empty or
# malformed host is refused.
func wireHost(host as string) as string {
    if (len($host) == 0) {
        refuseOption("the host is empty");
    }
    def bare as string init bareHost($host);
    if (strings.contains($bare, ":")) {
        if (not regex.matches('^[0-9A-Fa-f:.]+(%[0-9A-Za-z._-]+)?$', $bare)) {
            refuseOption("malformed host \"" + $host + "\"");
        }
        return "[" + $bare + "]";
    }
    def ascii as string init "";
    try {
        $ascii = idna.toAscii($host);
    } catch (e) {
        if ($e.kind != "idna") {
            throw $e;
        }
        refuseOption("malformed host \"" + $host + "\": " + $e.message);
    }
    return $ascii;
}

# isSharedKind reports whether an error kind has the same meaning everywhere, so
# a handler that rewraps errors passes it on.
func isSharedKind(kind as string) as bool {
    return $kind == "limit" or $kind == "timeout" or $kind == "closed" or $kind == "cancelled";
}

# dropConn closes a connection whose stream is out of step, so the next call
# throws "closed" instead of reading a reply that is not its own. A failing
# close still closes the handle, and must not hide the error being passed on.
func dropConn(conn as net.Conn) as null {
    try {
        net.close($conn);
    } catch (e) {
        return;
    }
    return;
}

# isOpen reports whether the connection's handle was not closed yet.
func isOpen(conn as net.Conn) as bool {
    try {
        net.setWriteDeadline($conn, 0);
    } catch (e) {
        if ($e.kind == "closed") {
            return false;
        }
        throw $e;
    }
    return true;
}
