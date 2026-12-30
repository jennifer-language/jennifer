# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0

/**
 * IP addresses and CIDR networks, IPv4 and IPv6. Parse an address or a
 * `address/prefix` block, test membership, and compute netmask / broadcast -
 * for allow-lists and subnet math. An `Address` holds its raw bytes (4 for IPv4,
 * 16 for IPv6, network byte order); a `Network` pairs a base address with a
 * prefix length. Pure Jennifer over `strings` + `convert` and the bitwise
 * operators; both binaries. `parseAddress` folds an IPv4-mapped IPv6 literal
 * (`::ffff:a.b.c.d`) down to a v4 `Address` so it can't slip past a v4
 * allow-list (see `unmap`).
 * @module ipnet
 * @example
 * import "ipnet.j" as ipnet;
 * def net as ipnet.Network init ipnet.parse("192.168.1.0/24");
 * def ip as ipnet.Address init ipnet.parseAddress("192.168.1.42");
 * def inside as bool init ipnet.contains($net, $ip);   # true
 */
use io;
use strings;
use convert;
use lists;

/**
 * An IP address as raw bytes.
 * @field version {int} the IP version: 4 or 6
 * @field octets {bytes} the address bytes (4 for IPv4, 16 for IPv6), network byte order
 */
export def struct Address {
    version as int,
    octets as bytes
};

/**
 * A CIDR network: a base address (host bits zeroed) plus a prefix length.
 * @field addr {Address} the network base address
 * @field prefix {int} the prefix length (0..32 for IPv4, 0..128 for IPv6)
 */
export def struct Network {
    addr as Address,
    prefix as int
};

# --- errors (private) -------------------------------------------------------

func fail(msg as string) {
    throw Error{kind: "ipnet", message: $msg};
}

# failLimit throws the generic "limit" kind for a reached size cap.
func failLimit(msg as string) {
    throw Error{kind: "limit", message: $msg};
}

# --- small parsers (private) ------------------------------------------------

# parseDecimal reads a non-negative decimal integer, rejecting empty / non-digit
# input with a clean ipnet error (avoids convert's generic message).
func parseDecimal(s as string) {
    if (len($s) == 0) {
        fail("empty number");
    }
    # Reject leading zeros: many host stacks read a leading-zero octet as octal,
    # so accepting "010" as decimal 10 lets an allow-list disagree with the
    # kernel (an SSRF / allow-list-bypass vector). Cap the length too.
    if (len($s) > 1 and strings.startsWith($s, "0")) {
        fail("leading zeros are not allowed: '" + $s + "'");
    }
    if (len($s) > 10) {
        fail("number too long: '" + $s + "'");
    }
    def v as int init 0;
    for (def ch in strings.chars($s)) {
        def d as int init strings.indexOf("0123456789", $ch);
        if ($d < 0) {
            fail("invalid decimal: '" + $s + "'");
        }
        $v = $v * 10 + $d;
    }
    return $v;
}

# parse4 parses dotted-quad IPv4 into 4 bytes.
func parse4(s as string) {
    def parts as list of string init strings.split($s, ".");
    if (not (len($parts) == 4)) {
        fail("IPv4 address needs 4 octets: " + $s);
    }
    def out as bytes;
    for (def p in $parts) {
        def v as int init parseDecimal($p);
        if ($v < 0 or $v > 255) {
            fail("IPv4 octet out of range 0..255: " + $s);
        }
        $out[] = $v;
    }
    return $out;
}

# parseGroup parses one 1-4 digit IPv6 hex group into a 16-bit int.
func parseGroup(g as string) {
    if (len($g) == 0 or len($g) > 4) {
        fail("invalid IPv6 group: '" + $g + "'");
    }
    def v as int init 0;
    for (def ch in strings.chars($g)) {
        def d as int init strings.indexOf("0123456789abcdef", strings.lower($ch));
        if ($d < 0) {
            fail("invalid hex digit in IPv6 group: '" + $g + "'");
        }
        $v = ($v << 4) + $d;
    }
    return $v;
}

# tokensToGroups turns colon-separated IPv6 tokens into 16-bit groups, expanding
# a final embedded IPv4 (a token containing ".") into its two groups.
func tokensToGroups(tokens as list of string) {
    def groups as list of int init [];
    def n as int init len($tokens);
    def i as int init 0;
    while ($i < $n) {
        def t as string init $tokens[$i];
        if (strings.contains($t, ".")) {
            if (not ($i == $n - 1)) {
                fail("embedded IPv4 must be the last component");
            }
            def quad as bytes init parse4($t);
            $groups[] = $quad[0] * 256 + $quad[1];
            $groups[] = $quad[2] * 256 + $quad[3];
        } else {
            $groups[] = parseGroup($t);
        }
        $i = $i + 1;
    }
    return $groups;
}

# parse6 parses an IPv6 address (with optional `::` compression and embedded
# IPv4) into 16 bytes.
func parse6(s as string) {
    def groups as list of int init [];
    def dbl as int init strings.indexOf($s, "::");
    if ($dbl >= 0) {
        def leftS as string init $s[..$dbl];
        def rightS as string init $s[$dbl + 2..];
        if (strings.contains($rightS, "::")) {
            fail("multiple '::' in IPv6 address: " + $s);
        }
        # An embedded IPv4 is only the final 32 bits (RFC 4291): it may appear in
        # the tail, never in the head before '::'.
        if (strings.contains($leftS, ".")) {
            fail("embedded IPv4 must be the last component: " + $s);
        }
        def headG as list of int init [];
        if (not ($leftS == "")) {
            $headG = tokensToGroups(strings.split($leftS, ":"));
        }
        def tailG as list of int init [];
        if (not ($rightS == "")) {
            $tailG = tokensToGroups(strings.split($rightS, ":"));
        }
        def explicit as int init len($headG) + len($tailG);
        if ($explicit > 7) {
            fail("too many groups around '::' in IPv6 address: " + $s);
        }
        for (def g in $headG) {
            $groups[] = $g;
        }
        def fill as int init 8 - $explicit;
        def z as int init 0;
        while ($z < $fill) {
            $groups[] = 0;
            $z = $z + 1;
        }
        for (def g in $tailG) {
            $groups[] = $g;
        }
    } else {
        $groups = tokensToGroups(strings.split($s, ":"));
        if (not (len($groups) == 8)) {
            fail("IPv6 address needs 8 groups: " + $s);
        }
    }
    def out as bytes;
    for (def g in $groups) {
        $out[] = ($g >> 8) & 0xff;
        $out[] = $g & 0xff;
    }
    return $out;
}

# --- address parse / format (exported) --------------------------------------

# parseRaw parses an address to its literal version WITHOUT folding a v4-mapped
# v6 form down to v4 - so a caller (like `parse`) that needs the literal's own
# version and bit-width can decide the fold itself. `parseAddress` layers `unmap`
# on top.
func parseRaw(s as string) {
    if (strings.contains($s, ":")) {
        return Address{version: 6, octets: parse6($s)};
    }
    if (strings.contains($s, ".")) {
        return Address{version: 4, octets: parse4($s)};
    }
    fail("not an IP address: " + $s);
}

/**
 * Parse a bare IP address (IPv4 dotted-quad or IPv6, with `::` compression and
 * embedded IPv4 supported).
 * @param s {string} the address text
 * @return {Address} the parsed address
 * @throws {Error} kind "ipnet" on malformed input
 */
export func parseAddress(s as string) as Address {
    return unmap(parseRaw($s));
}

/**
 * Fold an IPv4-mapped IPv6 address (`::ffff:a.b.c.d`, the `::ffff:0:0/96`
 * range) down to the plain IPv4 `Address` it represents; any other address is
 * returned unchanged. Without this, `::ffff:127.0.0.1` stays a version-6
 * `Address` and silently misses a version-4 network in a `contains` allow-list
 * / deny-list check - a bypass of exactly the kind the leading-zero and
 * embedded-IPv4 guards already close. `parseAddress` applies it, so a
 * v4-mapped literal parses straight to a v4 `Address`. The deprecated
 * IPv4-compatible form (`::a.b.c.d`) is intentionally left alone: it is
 * ambiguous with low addresses like `::1` and unmapping it would be wrong.
 * @param addr {Address} the address to normalize
 * @return {Address} a v4 Address if `addr` was v4-mapped, else `addr` unchanged
 */
export func unmap(addr as Address) as Address {
    if (not ($addr.version == 6)) {
        return $addr;
    }
    if (not (len($addr.octets) == 16)) {
        return $addr;
    }
    def i as int init 0;
    while ($i < 10) {
        if (not ($addr.octets[$i] == 0)) {
            return $addr;
        }
        $i = $i + 1;
    }
    if (not ($addr.octets[10] == 0xff and $addr.octets[11] == 0xff)) {
        return $addr;
    }
    return Address{version: 4, octets: $addr.octets[12..16]};
}

# format4 renders 4 bytes as dotted-quad.
func format4(octets as bytes) {
    return "{$octets[0]}.{$octets[1]}.{$octets[2]}.{$octets[3]}";
}

# hexGroup renders a 16-bit group as lowercase hex with no leading zeros.
func hexGroup(g as int) {
    return io.sprintf("%d|base=16", $g);
}

# format6 renders 16 bytes as canonical IPv6 (RFC 5952): lowercase, no leading
# zeros, and the longest run of >= 2 zero groups compressed to `::` (leftmost on
# a tie).
func format6(octets as bytes) {
    def groups as list of int init [];
    def i as int init 0;
    while ($i < 16) {
        $groups[] = $octets[$i] * 256 + $octets[$i + 1];
        $i = $i + 2;
    }
    # longest zero run
    def bestStart as int init -1;
    def bestLen as int init 0;
    def curStart as int init -1;
    def curLen as int init 0;
    def j as int init 0;
    while ($j < 8) {
        if ($groups[$j] == 0) {
            if ($curStart < 0) {
                $curStart = $j;
                $curLen = 0;
            }
            $curLen = $curLen + 1;
            if ($curLen > $bestLen) {
                $bestLen = $curLen;
                $bestStart = $curStart;
            }
        } else {
            $curStart = -1;
            $curLen = 0;
        }
        $j = $j + 1;
    }
    if ($bestLen < 2) {
        # no compression: join all 8 groups
        def all as list of string init [];
        def k as int init 0;
        while ($k < 8) {
            $all[] = hexGroup($groups[$k]);
            $k = $k + 1;
        }
        return strings.join($all, ":");
    }
    def leftHex as list of string init [];
    def m as int init 0;
    while ($m < $bestStart) {
        $leftHex[] = hexGroup($groups[$m]);
        $m = $m + 1;
    }
    def rightHex as list of string init [];
    $m = $bestStart + $bestLen;
    while ($m < 8) {
        $rightHex[] = hexGroup($groups[$m]);
        $m = $m + 1;
    }
    return strings.join($leftHex, ":") + "::" + strings.join($rightHex, ":");
}

/**
 * Render an address to its canonical string (IPv4 dotted-quad, or RFC 5952
 * canonical IPv6).
 * @param addr {Address} the address
 * @return {string} the canonical text
 */
export func toString(addr as Address) as string {
    if ($addr.version == 4) {
        return format4($addr.octets);
    }
    return format6($addr.octets);
}

# --- CIDR (exported) --------------------------------------------------------

# applyMask zeros the host bits of octets beyond the given prefix.
func applyMask(octets as bytes, prefix as int) {
    def out as bytes;
    def n as int init len($octets);
    def i as int init 0;
    while ($i < $n) {
        def bitsLeft as int init $prefix - $i * 8;
        def b as int init $octets[$i];
        if ($bitsLeft <= 0) {
            $b = 0;
        } elseif ($bitsLeft < 8) {
            def mask as int init (0xff << (8 - $bitsLeft)) & 0xff;
            $b = $b & $mask;
        }
        $out[] = $b;
        $i = $i + 1;
    }
    return $out;
}

/**
 * Parse a CIDR block `address/prefix` into a `Network` with host bits zeroed.
 * The prefix range is taken from the **literal**, so an IPv6 v4-mapped block
 * (`::ffff:0:0/96`) is accepted as a /96 and then folded to its v4 equivalent
 * (`0.0.0.0/0`, i.e. the prefix is translated down by the 96-bit v4-mapped
 * offset) - mirroring how `parseAddress` folds a v4-mapped address. A block with
 * a prefix shorter than 96 stays a genuine v6 network (it spans beyond the
 * v4-mapped range).
 * @param cidr {string} the CIDR text (e.g. "10.0.0.0/8" or "2001:db8::/32")
 * @return {Network} the network
 * @throws {Error} kind "ipnet" on malformed input or an out-of-range prefix
 */
export func parse(cidr as string) as Network {
    def slash as int init strings.indexOf($cidr, "/");
    if ($slash < 0) {
        fail("CIDR needs a '/prefix': " + $cidr);
    }
    # Parse to the literal's own version (no v4-mapped fold yet) so the prefix is
    # validated against the literal's bit-width, not the post-fold one.
    def raw as Address init parseRaw($cidr[..$slash]);
    def prefix as int init parseDecimal($cidr[$slash + 1..]);
    def maxp as int init 32;
    if ($raw.version == 6) {
        $maxp = 128;
    }
    if ($prefix > $maxp) {
        fail("prefix out of range 0..{$maxp}: " + $cidr);
    }
    def masked as Address init Address{
        version: $raw.version,
        octets: applyMask($raw.octets, $prefix)
    };
    # Fold a v4-mapped IPv6 block down to v4 only when it lies wholly inside
    # ::ffff:0:0/96 (prefix >= 96), translating the prefix by the 96-bit offset.
    if ($raw.version == 6 and $prefix >= 96) {
        def folded as Address init unmap($masked);
        if ($folded.version == 4) {
            return Network{addr: $folded, prefix: $prefix - 96};
        }
    }
    return Network{addr: $masked, prefix: $prefix};
}

/**
 * Render a network as `address/prefix`.
 * @param net {Network} the network
 * @return {string} the CIDR text
 */
export func networkString(net as Network) as string {
    return toString($net.addr) + "/{$net.prefix}";
}

# bytesEqual compares two byte slices.
func bytesEqual(a as bytes, b as bytes) {
    if (not (len($a) == len($b))) {
        return false;
    }
    def i as int init 0;
    while ($i < len($a)) {
        if (not ($a[$i] == $b[$i])) {
            return false;
        }
        $i = $i + 1;
    }
    return true;
}

/**
 * Whether an address falls within a network (same version and matching prefix
 * bits). A version mismatch is simply false.
 * @param net {Network} the network
 * @param addr {Address} the address to test
 * @return {bool} true if the address is in the network
 */
export func contains(net as Network, addr as Address) as bool {
    if (not ($addr.version == $net.addr.version)) {
        return false;
    }
    return bytesEqual(applyMask($addr.octets, $net.prefix), $net.addr.octets);
}

/**
 * Whether two addresses are equal (same version and bytes).
 * @param a {Address} the first address
 * @param b {Address} the second address
 * @return {bool} true if equal
 */
export func equal(a as Address, b as Address) as bool {
    if (not ($a.version == $b.version)) {
        return false;
    }
    return bytesEqual($a.octets, $b.octets);
}

/**
 * The IP version of an address (4 or 6).
 * @param addr {Address} the address
 * @return {int} 4 or 6
 */
export func version(addr as Address) as int {
    return $addr.version;
}

/**
 * The netmask of a network as an address (e.g. 255.255.255.0 for a /24).
 * @param net {Network} the network
 * @return {Address} the netmask address
 */
export func netmask(net as Network) as Address {
    def out as bytes;
    def n as int init len($net.addr.octets);
    def i as int init 0;
    while ($i < $n) {
        def bitsLeft as int init $net.prefix - $i * 8;
        def b as int init 0;
        if ($bitsLeft >= 8) {
            $b = 0xff;
        } elseif ($bitsLeft > 0) {
            $b = (0xff << (8 - $bitsLeft)) & 0xff;
        }
        $out[] = $b;
        $i = $i + 1;
    }
    return Address{version: $net.addr.version, octets: $out};
}

/**
 * The broadcast (last) address of a network - every host bit set. For IPv4 this
 * is the broadcast address; for IPv6 it is the last address in the block.
 * @param net {Network} the network
 * @return {Address} the last address in the network
 */
export func broadcast(net as Network) as Address {
    def out as bytes;
    def n as int init len($net.addr.octets);
    def i as int init 0;
    while ($i < $n) {
        def bitsLeft as int init $net.prefix - $i * 8;
        def b as int init $net.addr.octets[$i];
        if ($bitsLeft <= 0) {
            $b = 0xff;
        } elseif ($bitsLeft < 8) {
            def hostmask as int init (0xff >> $bitsLeft) & 0xff;
            $b = $b | $hostmask;
        }
        $out[] = $b;
        $i = $i + 1;
    }
    return Address{version: $net.addr.version, octets: $out};
}

# --- byte arithmetic (private) ----------------------------------------------

# copyBytes returns a fresh copy of an address's octets (so an in-place edit
# never mutates the caller's value - though value semantics already copy).
func copyBytes(octets as bytes) {
    def out as bytes;
    def i as int init 0;
    while ($i < len($octets)) {
        $out[] = $octets[$i];
        $i = $i + 1;
    }
    return $out;
}

# addAt adds `amount` to byte `idx` (big-endian) and propagates the carry left.
# Callers that stay within the address size (split) never overflow; the general
# increment path (`next`) checks the final carry itself.
func addAt(octets as bytes, idx as int, amount as int) {
    def out as bytes init copyBytes($octets);
    def carry as int init $amount;
    def j as int init $idx;
    while ($j >= 0 and $carry > 0) {
        def v as int init $out[$j] + $carry;
        $out[$j] = $v & 0xff;
        $carry = $v >> 8;
        $j = $j - 1;
    }
    return $out;
}

# incBytes returns octets + 1, or fails when the address is already the last
# (all-ones) address of its version.
func incBytes(octets as bytes) {
    def out as bytes init copyBytes($octets);
    def carry as int init 1;
    def j as int init len($out) - 1;
    while ($j >= 0 and $carry > 0) {
        def v as int init $out[$j] + $carry;
        $out[$j] = $v & 0xff;
        $carry = $v >> 8;
        $j = $j - 1;
    }
    if ($carry > 0) {
        fail("address overflow: already the last address");
    }
    return $out;
}

# decBytes returns octets - 1, or fails when the address is already all-zero.
func decBytes(octets as bytes) {
    def out as bytes init copyBytes($octets);
    def borrow as int init 1;
    def j as int init len($out) - 1;
    while ($j >= 0 and $borrow > 0) {
        def v as int init $out[$j] - $borrow;
        if ($v < 0) {
            $out[$j] = $v + 256;
            $borrow = 1;
        } else {
            $out[$j] = $v;
            $borrow = 0;
        }
        $j = $j - 1;
    }
    if ($borrow > 0) {
        fail("address underflow: already the first address");
    }
    return $out;
}

# bitsFor returns the address width in bits for a version (32 or 128).
func bitsFor(addr as Address) {
    if ($addr.version == 6) {
        return 128;
    }
    return 32;
}

# --- ordering / iteration (exported) ----------------------------------------

/**
 * The next address after `addr` (numerically +1). Throws at the last address of
 * the version (255.255.255.255 / all-ones IPv6) - there is no successor.
 * @param addr {Address} the address
 * @return {Address} the following address
 * @throws {Error} kind "ipnet" at the last address
 */
export func next(addr as Address) as Address {
    return Address{version: $addr.version, octets: incBytes($addr.octets)};
}

/**
 * The previous address before `addr` (numerically -1). Throws at the first
 * address (0.0.0.0 / ::).
 * @param addr {Address} the address
 * @return {Address} the preceding address
 * @throws {Error} kind "ipnet" at the first address
 */
export func prev(addr as Address) as Address {
    return Address{version: $addr.version, octets: decBytes($addr.octets)};
}

/**
 * Order two addresses: -1 if `a < b`, 0 if equal, 1 if `a > b`. Different
 * versions order v4 before v6 (a stable, if arbitrary, total order for sorting).
 * @param a {Address} the first address
 * @param b {Address} the second address
 * @return {int} -1, 0, or 1
 */
export func compare(a as Address, b as Address) as int {
    if (not ($a.version == $b.version)) {
        if ($a.version < $b.version) {
            return -1;
        }
        return 1;
    }
    def i as int init 0;
    while ($i < len($a.octets)) {
        if ($a.octets[$i] < $b.octets[$i]) {
            return -1;
        }
        if ($a.octets[$i] > $b.octets[$i]) {
            return 1;
        }
        $i = $i + 1;
    }
    return 0;
}

# --- subnet math (exported) -------------------------------------------------

/**
 * The total number of addresses in a network (2 ^ host-bits). Throws when the
 * block is too large to hold in an `int` (an IPv4 prefix is always fine; an IPv6
 * prefix must be >= 66). For usable-host semantics see `firstUsable` /
 * `lastUsable`.
 * @param net {Network} the network
 * @return {int} the count of addresses in the block
 * @throws {Error} kind "limit" when the block exceeds the int range
 */
export func hostCount(net as Network) as int {
    def bits as int init bitsFor($net.addr);
    def hostbits as int init $bits - $net.prefix;
    if ($hostbits > 62) {
        failLimit("network too large to count (prefix < {$bits - 62})");
    }
    return 1 << $hostbits;
}

/**
 * The first usable host address of a network. For IPv4 this is the address after
 * the network base (the base is the network address), except a /31 (RFC 3021
 * point-to-point, both addresses usable) and a /32 (single host), where it is the
 * base itself. For IPv6 it is the base + 1 (skipping the subnet-router anycast),
 * except /127 and /128 where it is the base.
 * @param net {Network} the network
 * @return {Address} the first usable address
 */
export func firstUsable(net as Network) as Address {
    def bits as int init bitsFor($net.addr);
    if ($net.prefix >= $bits - 1) {
        return $net.addr;
    }
    return next($net.addr);
}

/**
 * The last usable host address of a network. For IPv4 this is the address before
 * the broadcast address, except a /31 or /32 (where the last address is usable).
 * IPv6 has no broadcast address, so the last address of the block is usable.
 * @param net {Network} the network
 * @return {Address} the last usable address
 */
export func lastUsable(net as Network) as Address {
    def bits as int init bitsFor($net.addr);
    def last as Address init broadcast($net);
    if ($net.prefix >= $bits - 1) {
        return $last;
    }
    if ($net.addr.version == 4) {
        return Address{version: 4, octets: decBytes($last.octets)};
    }
    return $last;
}

/**
 * Every usable host address of a network, in ascending order (from `firstUsable`
 * to `lastUsable` inclusive). Capped at 65536 addresses - a larger block throws,
 * so materializing a whole /8 cannot exhaust memory; walk those with `next`
 * instead.
 * @param net {Network} the network
 * @return {list of Address} the usable host addresses
 * @throws {Error} kind "limit" when the block has more than 65536 addresses
 *   (or exceeds the int range)
 */
export func hosts(net as Network) as list of Address {
    def cnt as int init hostCount($net);
    if ($cnt > 65536) {
        failLimit("network has too many addresses to list ({$cnt}); iterate with next()");
    }
    def out as list of Address init [];
    def cur as Address init firstUsable($net);
    def last as Address init lastUsable($net);
    def more as bool init true;
    while ($more) {
        $out[] = $cur;
        if (equal($cur, $last)) {
            $more = false;
        } else {
            $cur = next($cur);
        }
    }
    return $out;
}

# strideAdd advances an aligned network base by one block of `prefix` (adds
# 2 ^ (bits - prefix)) - used to walk the subnets of a split.
func strideAdd(octets as bytes, prefix as int) {
    def bi as int init ($prefix - 1) // 8;
    def k as int init $prefix - $bi * 8;
    def inc as int init 1 << (8 - $k);
    return addAt($octets, $bi, $inc);
}

/**
 * Divide a network into the equal subnets of a longer prefix (e.g. a /24 into
 * four /26s). Returns them in ascending order. Capped at 65536 subnets (a
 * `newPrefix` no more than 16 bits longer than the network prefix).
 * @param net {Network} the network to split
 * @param newPrefix {int} the subnet prefix length (>= net.prefix, <= version max)
 * @return {list of Network} the subnets
 * @throws {Error} kind "ipnet" on a bad prefix, kind "limit" for more than
 *   65536 subnets
 */
export func split(net as Network, newPrefix as int) as list of Network {
    def bits as int init bitsFor($net.addr);
    if ($newPrefix < $net.prefix or $newPrefix > $bits) {
        fail("split prefix must be between {$net.prefix} and {$bits}");
    }
    def added as int init $newPrefix - $net.prefix;
    if ($added > 16) {
        failLimit("split would produce more than 65536 subnets; use a shorter newPrefix");
    }
    def count as int init 1 << $added;
    def out as list of Network init [];
    def cur as bytes init copyBytes($net.addr.octets);
    def i as int init 0;
    while ($i < $count) {
        $out[] = Network{
            addr: Address{version: $net.addr.version, octets: $cur},
            prefix: $newPrefix
        };
        if ($i + 1 < $count) {
            $cur = strideAdd($cur, $newPrefix);
        }
        $i = $i + 1;
    }
    return $out;
}

/**
 * Whether two networks share any address. Different versions never overlap.
 * @param a {Network} the first network
 * @param b {Network} the second network
 * @return {bool} true if the blocks intersect
 */
export func overlaps(a as Network, b as Network) as bool {
    if (not ($a.addr.version == $b.addr.version)) {
        return false;
    }
    return contains($a, $b.addr) or contains($b, $a.addr);
}

/**
 * Whether `child` is wholly contained in `parent` (a subnet of it, or equal).
 * Different versions are never a subnet.
 * @param child {Network} the candidate subnet
 * @param parent {Network} the enclosing network
 * @return {bool} true if child lies inside parent
 */
export func subnetOf(child as Network, parent as Network) as bool {
    if (not ($child.addr.version == $parent.addr.version)) {
        return false;
    }
    if ($child.prefix < $parent.prefix) {
        return false;
    }
    return contains($parent, $child.addr);
}

# --- aggregation (exported) -------------------------------------------------

# netSortKey builds a string sort key that orders networks by base address then
# prefix (the `netLess` order), for one `lists.sortBy` pass. Each octet is a
# 3-digit zero-padded decimal, so lexicographic key order equals the
# bytewise-unsigned `compare` order - an int key cannot hold a 128-bit IPv6
# address - and the padded prefix sorts a broader block first on an equal base.
# Within one aggregateSame call every network is the same version, so octet counts
# are uniform and the keys are mutually comparable.
func pad3(n as int) {
    def s as string init convert.toString($n);
    while (len($s) < 3) {
        $s = "0" + $s;
    }
    return $s;
}

func netSortKey(nw as Network) {
    def parts as list of string init [];
    def i as int init 0;
    while ($i < len($nw.addr.octets)) {
        $parts[] = pad3($nw.addr.octets[$i]);
        $i = $i + 1;
    }
    $parts[] = pad3($nw.prefix);
    return strings.join($parts, "");
}

# dropCovered removes any network contained in another kept (broader-or-equal)
# network in one linear pass over the netLess-sorted list. After the sort a cover
# immediately precedes every block it covers and is itself uncovered, so testing
# each network against the most recent kept block suffices: an earlier cover would
# also have covered that kept block, so it could not have been kept.
func dropCovered(sorted as list of Network) {
    def kept as list of Network init [];
    def last as Network;
    def haveLast as bool init false;
    for (def nw in $sorted) {
        def covered as bool init false;
        if ($haveLast and $last.prefix <= $nw.prefix and contains($last, $nw.addr)) {
            $covered = true;
        }
        if (not $covered) {
            $kept[] = $nw;
            $last = $nw;
            $haveLast = true;
        }
    }
    return $kept;
}

# siblings: two equal-prefix networks that are the two halves of one shorter
# block (same /(prefix-1) parent, different bases) - so they merge into it.
func siblings(a as Network, b as Network) {
    if (not ($a.addr.version == $b.addr.version)) {
        return false;
    }
    if (not ($a.prefix == $b.prefix) or $a.prefix < 1) {
        return false;
    }
    if (equal($a.addr, $b.addr)) {
        return false;
    }
    def pa as bytes init applyMask($a.addr.octets, $a.prefix - 1);
    def pb as bytes init applyMask($b.addr.octets, $b.prefix - 1);
    return bytesEqual($pa, $pb);
}

func parentOf(nw as Network) {
    return Network{
        addr: Address{
            version: $nw.addr.version,
            octets: applyMask($nw.addr.octets, $nw.prefix - 1)
        },
        prefix: $nw.prefix - 1
    };
}

# aggregateSame merges one version's networks to the minimal covering set in
# O(n log n): sort once, drop contained blocks in one linear pass, then fold
# sibling pairs with a stack in one pass. The old code rescanned for one pair per
# round and re-normalised the whole list each round (O(k * n^2)).
func aggregateSame(nets as list of Network) {
    if (len($nets) == 0) {
        return $nets;
    }
    def sorted as list of Network init lists.sortBy($nets, netSortKey);
    def kept as list of Network init dropCovered($sorted);
    return mergeSiblings($kept);
}

# mergeSiblings folds adjacent sibling pairs (the two halves of one shorter block)
# into their parent using a stack. The sorted, covered-dropped input puts the two
# halves of a parent adjacent, and a freshly formed parent may itself be the
# sibling of the block now on top, so the merge re-checks the top after each fold.
# `sp` is the logical stack height (the backing list is never sliced).
func mergeSiblings(nets as list of Network) {
    def stack as list of Network init [];
    def sp as int init 0;
    for (def nw in $nets) {
        def cur as Network init $nw;
        def merging as bool init true;
        while ($merging) {
            $merging = false;
            if ($sp > 0 and siblings($stack[$sp - 1], $cur)) {
                $cur = parentOf($cur);
                $sp = $sp - 1;
                $merging = true;
            }
        }
        if ($sp < len($stack)) {
            $stack[$sp] = $cur;
        } else {
            $stack[] = $cur;
        }
        $sp = $sp + 1;
    }
    def out as list of Network init [];
    def i as int init 0;
    while ($i < $sp) {
        $out[] = $stack[$i];
        $i = $i + 1;
    }
    return $out;
}

/**
 * Collapse a list of networks into the minimal equivalent set: contained blocks
 * are dropped and adjacent sibling pairs are merged into their shorter parent
 * (e.g. 192.168.0.0/25 + 192.168.0.128/25 -> 192.168.0.0/24). IPv4 and IPv6
 * entries are aggregated independently; the result is sorted ascending.
 * @param nets {list of Network} the networks to aggregate
 * @return {list of Network} the minimal covering set
 */
export func aggregate(nets as list of Network) as list of Network {
    def v4 as list of Network init [];
    def v6 as list of Network init [];
    for (def nw in $nets) {
        if ($nw.addr.version == 4) {
            $v4[] = $nw;
        } else {
            $v6[] = $nw;
        }
    }
    def out as list of Network init [];
    for (def r in aggregateSame($v4)) {
        $out[] = $r;
    }
    for (def r in aggregateSame($v6)) {
        $out[] = $r;
    }
    return $out;
}

# --- classification (exported) ----------------------------------------------

/**
 * The address scope: which well-known category an address falls in. A total,
 * disjoint classification - every address is exactly one `Scope` - so the
 * `is*` predicates are thin wrappers over it and a caller can `match` on the
 * whole set. `Reserved` covers the special-purpose ranges that are neither a
 * normal global unicast address nor one of the named categories (documentation,
 * benchmarking, shared CGNAT space, IETF protocol assignments, and other
 * reserved blocks), per the IANA special-purpose address registries.
 */
export def enum Scope {
    Global,
    Private,
    Loopback,
    LinkLocal,
    Multicast,
    Unspecified,
    Reserved
};

# allZero: the unspecified address (0.0.0.0 or ::) has every octet zero.
func allZero(addr as Address) {
    def i as int init 0;
    while ($i < len($addr.octets)) {
        if (not ($addr.octets[$i] == 0)) {
            return false;
        }
        $i = $i + 1;
    }
    return true;
}

# The two reserved* functions test the blocks of the IANA IPv4 and IPv6
# Special-Purpose Address Registries that are not globally reachable (or, for
# 6to4, not said to be) and have no named Scope of their own. The checks compare
# octets and groups: a server classifies an address per request.

# reservedV4 reports whether an IPv4 address with the octets o is Reserved.
func reservedV4(o as bytes) as bool {
    def a as int init $o[0];
    def b as int init $o[1];
    def c as int init $o[2];
    if ($a == 0 or $a >= 240) { # 0.0.0.0/8 "this network", 240.0.0.0/4 reserved
        return true;
    }
    if ($a == 100) { # 100.64.0.0/10 shared address space (CGNAT)
        return $b >= 64 and $b < 128;
    }
    if ($a == 192 and $b == 0 and $c == 0) {
        # 192.0.0.0/24 IETF protocol assignments, of which 192.0.0.9 (port
        # control protocol anycast) and 192.0.0.10 (TURN anycast) are global
        return $o[3] != 9 and $o[3] != 10;
    }
    return ($a == 192 and $b == 0 and $c == 2) or # 192.0.2.0/24 documentation
        ($a == 192 and $b == 88 and $c == 99) or # 192.88.99.0/24 6to4 relay (deprecated)
        ($a == 198 and ($b == 18 or $b == 19)) or # 198.18.0.0/15 benchmarking
        ($a == 198 and $b == 51 and $c == 100) or # 198.51.100.0/24 documentation
        ($a == 203 and $b == 0 and $c == 113); # 203.0.113.0/24 documentation
}

# reservedV6 is reservedV4 for the octets o of an IPv6 address.
func reservedV6(o as bytes) as bool {
    def first as int init $o[0] * 256 + $o[1];
    def second as int init $o[2] * 256 + $o[3];
    if ($first == 0x2001 and $second < 0x200) {
        # 2001::/23 IETF protocol assignments (Teredo, benchmarking, ORCHID)
        return not assignedGlobal($o, $second);
    }
    return ($first == 0x2001 and $second == 0xDB8) or # 2001:db8::/32 documentation
        $first == 0x2002 or # 2002::/16 6to4 (deprecated): embeds any IPv4 address
        ($first == 0x3FFF and $second < 0x1000) or # 3fff::/20 documentation
        $first == 0x5F00; # 5f00::/16 segment routing (SRv6) SIDs
}

# assignedGlobal reports whether an address of 2001::/23, with the second group
# given, is in one of its globally reachable blocks.
func assignedGlobal(o as bytes, second as int) as bool {
    if ($second == 1) {
        # 2001:1::1 port control protocol, ::2 TURN and ::3 DNS-SD anycast
        def low as Address init Address{version: 6, octets: $o[4..15]};
        return allZero($low) and $o[15] >= 1 and $o[15] <= 3;
    }
    return $second == 3 or # 2001:3::/32 AMT
        ($second == 4 and $o[4] == 1 and $o[5] == 0x12) or # 2001:4:112::/48 AS112-v6
        ($second >= 0x20 and $second < 0x40); # 2001:20::/28 ORCHIDv2, 2001:30::/28 drone id
}

/**
 * Classify an address into its `Scope`. A v4-mapped IPv6 address is folded to v4
 * first (via `unmap`), so `::ffff:10.0.0.1` classifies as `Private`.
 * @param addr {Address} the address
 * @return {Scope} the address's scope
 */
export func scope(addr as Address) as Scope {
    def ip as Address init unmap($addr);
    if (allZero($ip)) {
        return Scope.Unspecified;
    }
    if ($ip.version == 4) {
        return scopeV4($ip.octets);
    }
    return scopeV6($ip.octets);
}

func scopeV4(o as bytes) as Scope {
    def a as int init $o[0];
    def b as int init $o[1];
    if ($a == 127) { # 127.0.0.0/8
        return Scope.Loopback;
    }
    if ($a == 169 and $b == 254) { # 169.254.0.0/16
        return Scope.LinkLocal;
    }
    if ($a >= 224 and $a < 240) { # 224.0.0.0/4
        return Scope.Multicast;
    }
    # 10.0.0.0/8, 172.16.0.0/12, 192.168.0.0/16
    if ($a == 10 or ($a == 172 and $b >= 16 and $b < 32) or ($a == 192 and $b == 168)) {
        return Scope.Private;
    }
    if (reservedV4($o)) {
        return Scope.Reserved;
    }
    return Scope.Global;
}

func scopeV6(o as bytes) as Scope {
    def a as int init $o[0];
    if ($a == 0xFF) { # ff00::/8
        return Scope.Multicast;
    }
    if ($a == 0xFE and $o[1] >= 0x80 and $o[1] < 0xC0) { # fe80::/10
        return Scope.LinkLocal;
    }
    if ($a == 0xFC or $a == 0xFD) { # fc00::/7
        return Scope.Private;
    }
    if ($a >= 0x20 and $a < 0x40 and not reservedV6($o)) { # 2000::/3
        return Scope.Global;
    }
    if ($o[15] == 1 and allZero(Address{version: 6, octets: $o[..15]})) { # ::1
        return Scope.Loopback;
    }
    return Scope.Reserved;
}

/**
 * Whether an address is a loopback address (127.0.0.0/8 or ::1).
 * @param addr {Address} the address
 * @return {bool} true if loopback
 */
export func isLoopback(addr as Address) as bool {
    return scope($addr) == Scope.Loopback;
}

/**
 * Whether an address is in private (RFC 1918) or IPv6 unique-local (fc00::/7)
 * space.
 * @param addr {Address} the address
 * @return {bool} true if private / ULA
 */
export func isPrivate(addr as Address) as bool {
    return scope($addr) == Scope.Private;
}

/**
 * Whether an address is multicast (224.0.0.0/4 or ff00::/8).
 * @param addr {Address} the address
 * @return {bool} true if multicast
 */
export func isMulticast(addr as Address) as bool {
    return scope($addr) == Scope.Multicast;
}

/**
 * Whether an address is link-local (169.254.0.0/16 or fe80::/10).
 * @param addr {Address} the address
 * @return {bool} true if link-local
 */
export func isLinkLocal(addr as Address) as bool {
    return scope($addr) == Scope.LinkLocal;
}

/**
 * Whether an address is the unspecified address (0.0.0.0 or ::).
 * @param addr {Address} the address
 * @return {bool} true if unspecified
 */
export func isUnspecified(addr as Address) as bool {
    return scope($addr) == Scope.Unspecified;
}

/**
 * Whether an address is a normal globally-routable unicast address - i.e. its
 * `scope` is `Global` (not private, loopback, link-local, multicast,
 * unspecified, or a reserved / documentation range). Best-effort, per the
 * well-known special-purpose registries.
 * @param addr {Address} the address
 * @return {bool} true if globally routable
 */
export func isGlobal(addr as Address) as bool {
    return scope($addr) == Scope.Global;
}
