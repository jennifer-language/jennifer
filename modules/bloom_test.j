# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# bloom_test.j - white-box tests for bloom.j. Run with:
#
#     jennifer test modules/bloom_test.j
#
# Pure probabilistic-set behaviour, no network. Non-membership results are
# deterministic here because SHA-256 and the filter parameters are fixed.
# bloom.j already `use`s hash / convert / lists, so the overlay only adds testing.
use testing;

func testNoFalseNegatives() {
    # Every added item must report present (the Bloom guarantee).
    def f as Filter init new(2048, 5);
    def items as list of string init ["alice", "bob", "carol", "dave", "eve", "frank"];
    $f = addAll($f, $items);
    for (def item in $items) {
        testing.assertTrue(mightContain($f, $item));
    }
}

func testAbsentReportFalse() {
    def f as Filter init addAll(new(2048, 5), ["alice", "bob", "carol"]);
    # Confirmed non-colliding non-members at these parameters.
    testing.assertTrue(not mightContain($f, "dave"));
    testing.assertTrue(not mightContain($f, "eve"));
    testing.assertTrue(mightContain($f, "alice"));
}

func testEmptyFilterAllAbsent() {
    def f as Filter init new(1024, 4);
    testing.assertTrue(not mightContain($f, "anything"));
    testing.assertTrue(not mightContain($f, ""));
}

func testAddIsValueSemantic() {
    def base as Filter init new(1024, 4);
    def withX as Filter init add($base, "x");
    testing.assertTrue(mightContain($withX, "x"));
    # the original filter is unchanged (add returned a fresh copy)
    testing.assertTrue(not mightContain($base, "x"));
}

func testFilterShape() {
    def f as Filter init new(1000, 3);
    testing.assertEqual($f.size, 1000);
    testing.assertEqual($f.hashes, 3);
    # 1000 bits pack into ceil(1000/8) = 125 bytes
    testing.assertEqual(len($f.bits), 125);
}

func testInvalidParamsThrow() {
    def threw as bool init false;
    try {
        new(0, 3);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "bloom");
    }
    testing.assertTrue($threw);
    def threwHashes as bool init false;
    try {
        new(64, 0);
    } catch (e) {
        $threwHashes = true;
    }
    testing.assertTrue($threwHashes);
}

func testOptimalSizing() {
    # Size for 500 elements at a 1% target false-positive rate.
    def f as Filter init optimal(500, 0.01);
    # The chosen shape should be far larger than the element count and use a
    # handful of hash functions.
    testing.assertTrue($f.size > 4000);
    testing.assertTrue($f.hashes >= 4);
    # Load it with 500 members.
    def items as list of string init [];
    def i as int init 0;
    while ($i < 500) {
        $items[] = "item{$i}";
        $i = $i + 1;
    }
    $f = addAll($f, $items);
    # No false negatives: every member reports present.
    $i = 0;
    while ($i < 500) {
        testing.assertTrue(mightContain($f, "item{$i}"));
        $i = $i + 1;
    }
    # Probe 500 non-members; the observed false-positive count should stay well
    # under 5% (the 1% target has plenty of headroom). Deterministic: SHA-256
    # and the derived filter parameters are fixed.
    def fp as int init 0;
    $i = 0;
    while ($i < 500) {
        if (mightContain($f, "absent{$i}")) {
            $fp = $fp + 1;
        }
        $i = $i + 1;
    }
    testing.assertTrue($fp < 25);
}

func testOptimalInvalidThrows() {
    def t1 as bool init false;
    try {
        optimal(0, 0.01);
    } catch (e) {
        $t1 = true;
        testing.assertEqual($e.kind, "bloom");
    }
    testing.assertTrue($t1);
    def t2 as bool init false;
    try {
        optimal(100, 0.0);
    } catch (e) {
        $t2 = true;
    }
    testing.assertTrue($t2);
    def t3 as bool init false;
    try {
        optimal(100, 1.0);
    } catch (e) {
        $t3 = true;
    }
    testing.assertTrue($t3);
}

func testSerializeRoundTrip() {
    def f as Filter init addAll(new(2048, 5), ["alice", "bob", "carol", "dave"]);
    def enc as bytes init serialize($f);
    def g as Filter init deserialize($enc);
    # Reconstructed shape is identical.
    testing.assertEqual($g.size, $f.size);
    testing.assertEqual($g.hashes, $f.hashes);
    testing.assertEqual(len($g.bits), len($f.bits));
    # Membership is preserved.
    testing.assertTrue(mightContain($g, "alice"));
    testing.assertTrue(mightContain($g, "dave"));
    # Re-encoding yields byte-identical output (proves an exact round-trip).
    def enc2 as bytes init serialize($g);
    testing.assertEqual(len($enc2), len($enc));
    def i as int init 0;
    while ($i < len($enc)) {
        testing.assertEqual($enc2[$i], $enc[$i]);
        $i = $i + 1;
    }
}

func testDeserializeRejectsGarbage() {
    def threw as bool init false;
    def junk as bytes;
    $junk[] = 1;
    $junk[] = 2;
    try {
        deserialize($junk);
    } catch (e) {
        $threw = true;
        testing.assertEqual($e.kind, "bloom");
    }
    testing.assertTrue($threw);
}

func testUnion() {
    def a as Filter init addAll(new(2048, 5), ["alice", "bob"]);
    def b as Filter init addAll(new(2048, 5), ["carol", "dave"]);
    # Snapshot a before the union to prove it is left unmodified.
    def aBefore as bytes init serialize($a);
    def u as Filter init union($a, $b);
    # The union holds the members of both inputs.
    testing.assertTrue(mightContain($u, "alice"));
    testing.assertTrue(mightContain($u, "bob"));
    testing.assertTrue(mightContain($u, "carol"));
    testing.assertTrue(mightContain($u, "dave"));
    # union is value-semantic: input a is unchanged.
    def aAfter as bytes init serialize($a);
    testing.assertEqual(len($aAfter), len($aBefore));
    def i as int init 0;
    while ($i < len($aBefore)) {
        testing.assertEqual($aAfter[$i], $aBefore[$i]);
        $i = $i + 1;
    }
    # merge is an alias for union.
    def m as Filter init union($a, $b);
    testing.assertTrue(mightContain($m, "carol"));
}

func testUnionMismatchThrows() {
    def threwSize as bool init false;
    try {
        union(new(1024, 4), new(2048, 4));
    } catch (e) {
        $threwSize = true;
        testing.assertEqual($e.kind, "bloom");
    }
    testing.assertTrue($threwSize);
    def threwK as bool init false;
    try {
        union(new(1024, 4), new(1024, 5));
    } catch (e) {
        $threwK = true;
    }
    testing.assertTrue($threwK);
}

# A size past MAX_SIZE is rejected before the bitvector is allocated (memory-DoS
# guard), as the generic "limit" kind; optimal's derived size hits the same cap.
func newOversized() {
    return new(MAX_SIZE + 1, 5);
}
func optimalOversized() {
    return optimal(1000000000, 0.0001);
}
func optimalPastInt() {
    return optimal(9223372036854775807, 0.0001);
}
func testSizeClamped() {
    testing.assertThrows("optimalPastInt", "limit");
    testing.assertThrows("newOversized", "limit");
    testing.assertThrows("optimalOversized", "limit");
}

# The hash count is capped: a crafted blob with a huge k is rejected rather than
# making every lookup loop billions of times.
func newTooManyHashes() {
    return new(64, 256);
}
func deserializeHugeK() {
    def b as bytes;
    for (def v in [0, 0, 0, 8, 0xff, 0xff, 0xff, 0xff, 0]) {
        $b[] = $v;
    }
    return deserialize($b);
}
func testHashCountCapped() {
    testing.assertThrows("newTooManyHashes", "limit");
    testing.assertThrows("deserializeHugeK", "limit");
    testing.assertEqual(new(64, 255).hashes, 255);
}

# optimal caps k at 255, the most new accepts: optimal(1, 1e-100) would
# otherwise ask new for 332 hashes and throw for parameters inside optimal's
# documented range.
func testOptimalCapsHashes() {
    def f as Filter init optimal(1, 1e-100);
    testing.assertEqual($f.hashes, MAX_HASHES);
    $f = add($f, "x");
    testing.assertTrue(mightContain($f, "x"));
    testing.assertEqual(optimal(1000, 0.01).hashes, 7); # an ordinary k is unchanged
}

# A well-formed blob whose size is one bit past MAX_SIZE (2^29 bits, 64 MiB of
# bits) is refused as new refuses that size. The 64 MiB
# payload is joined from 16 MiB pieces: jennifer-tiny caps one binary.make at
# 32 MiB.
func deserializeOversized() {
    def size as int init MAX_SIZE + 1;
    def hdr as bytes;
    for (def v in [
        ($size >> 24) & 255,
        ($size >> 16) & 255,
        ($size >> 8) & 255,
        $size & 255,
        0,
        0,
        0,
        4
    ]) {
        $hdr[] = $v;
    }
    def piece as bytes init binary.make(16777216);
    def blob as bytes init $hdr;
    for (def i in 0..4) {
        $blob = binary.concat($blob, $piece);
    }
    $blob[] = 0;
    testing.assertEqual(len($blob), 8 + ($size + 7) // 8);
    return deserialize($blob);
}
func testDeserializeRejectsOversizedFilter() {
    testing.assertThrows("deserializeOversized", "limit");
}

# The bits past `size` in the last byte are padding that add never sets: a blob
# with one of them set is refused, while the same blob with clear padding loads.
func paddedBlob(last as int) {
    def b as bytes;
    for (def v in [0, 0, 0, 12, 0, 0, 0, 3, 0, $last]) {
        $b[] = $v;
    }
    return $b;
}
func deserializeSetPadding() {
    return deserialize(paddedBlob(0x10));
}
func deserializeTopPadding() {
    return deserialize(paddedBlob(0x80));
}
func testDeserializeRejectsSetPadding() {
    testing.assertThrows("deserializeSetPadding", "bloom");
    testing.assertThrows("deserializeTopPadding", "bloom");
    # Bits 8..11 (the low nibble of the last byte) are inside the 12-bit filter.
    testing.assertEqual(deserialize(paddedBlob(0x0f)).size, 12);
    # A filled 12-bit filter round-trips: add never touches the padding.
    def f as Filter init addAll(new(12, 3), ["a", "b", "c", "d", "e", "f", "g"]);
    testing.assertEqual(serialize(deserialize(serialize($f))), serialize($f));
}

func testMergeIsUnion() {
    def a as Filter init add(new(64, 3), "a");
    def b as Filter init add(new(64, 3), "b");
    testing.assertEqual(merge($a, $b), union($a, $b));
}
