// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package archivelib

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

func str(s string) runtime.Value { return runtime.StringVal(s) }

func entriesVal(es []entry) runtime.Value {
	vs := make([]runtime.Value, len(es))
	for i, e := range es {
		vs[i] = makeEntry(e)
	}
	return runtime.ListVal(types.NamespacedStructType(LibraryName, "Entry"), vs)
}

func roundtrip(t *testing.T, format string, in []entry) []entry {
	t.Helper()
	packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), entriesVal(in)})
	if err != nil {
		t.Fatalf("%s pack: %v", format, err)
	}
	if packed.Kind != runtime.KindBytes {
		t.Fatalf("%s: pack returned %s, want bytes", format, packed.Kind)
	}
	back, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), packed})
	if err != nil {
		t.Fatalf("%s unpack: %v", format, err)
	}
	out := make([]entry, len(back.List()))
	for i, v := range back.List() {
		e, err := extractEntry(i, v)
		if err != nil {
			t.Fatalf("%s extract %d: %v", format, i, err)
		}
		out[i] = e
	}
	return out
}

func TestRoundTrip(t *testing.T) {
	in := []entry{
		{name: "a.txt", data: []byte("alpha"), mode: 0o644, mtime: 1700000000},
		{name: "dir/b.txt", data: []byte("bravo bravo bravo"), mode: 0o600, mtime: 1700000000},
	}
	for _, format := range []string{"tar", "zip", "tar.gz"} {
		out := roundtrip(t, format, in)
		if len(out) != len(in) {
			t.Fatalf("%s: got %d entries, want %d", format, len(out), len(in))
		}
		for i := range in {
			if out[i].name != in[i].name {
				t.Errorf("%s[%d] name = %q, want %q", format, i, out[i].name, in[i].name)
			}
			if string(out[i].data) != string(in[i].data) {
				t.Errorf("%s[%d] data = %q, want %q", format, i, out[i].data, in[i].data)
			}
		}
	}
}

func TestModeAndMtimePreserved(t *testing.T) {
	in := []entry{{name: "x", data: []byte("d"), mode: 0o600, mtime: 1700000000}}
	// tar preserves both exactly.
	tarOut := roundtrip(t, "tar", in)
	if tarOut[0].mode&0o777 != 0o600 {
		t.Errorf("tar mode = %o, want 600", tarOut[0].mode&0o777)
	}
	if tarOut[0].mtime != 1700000000 {
		t.Errorf("tar mtime = %d, want 1700000000", tarOut[0].mtime)
	}
	// zip preserves the permission bits (mtime uses the DOS field + an
	// extended timestamp; the permission round-trip is the stable assertion).
	zipOut := roundtrip(t, "zip", in)
	if zipOut[0].mode&0o777 != 0o600 {
		t.Errorf("zip mode = %o, want 600", zipOut[0].mode&0o777)
	}
}

// TestDefaultMode: Entry.mode declares the default 0o644 (M32.12), which an
// Entry built without the field gets; an explicit mode 0 is mode 0.
func TestDefaultMode(t *testing.T) {
	bare := runtime.NamespacedStructVal(LibraryName, "Entry", []runtime.StructField{
		{Name: "name", Value: str("x")}, {Name: "data", Value: runtime.BytesVal([]byte("d"))},
	})
	e, err := extractEntry(0, bare)
	if err != nil || e.mode != defaultMode {
		t.Fatalf("entry without mode: %o, %v, want %o", e.mode, err, defaultMode)
	}
	for _, format := range []string{"tar", "zip"} {
		out := roundtrip(t, format, []entry{{name: "x", data: []byte("d"), mode: 0}})
		if out[0].mode&0o777 != 0 {
			t.Errorf("%s: mode 0 = %o, want 0", format, out[0].mode&0o777)
		}
	}
}

func TestTarGzIsGzip(t *testing.T) {
	packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{
		str("tar.gz"), entriesVal([]entry{{name: "x", data: []byte("d")}})})
	if err != nil {
		t.Fatal(err)
	}
	if len(packed.Bytes()) < 2 || packed.Bytes()[0] != 0x1f || packed.Bytes()[1] != 0x8b {
		t.Errorf("tar.gz output is not gzip-framed: %x", packed.Bytes()[:min(4, len(packed.Bytes()))])
	}
}

func TestEmptyArchive(t *testing.T) {
	if out := roundtrip(t, "tar", nil); len(out) != 0 {
		t.Errorf("empty tar produced %d entries", len(out))
	}
	if out := roundtrip(t, "zip", nil); len(out) != 0 {
		t.Errorf("empty zip produced %d entries", len(out))
	}
}

func TestErrors(t *testing.T) {
	entries := entriesVal([]entry{{name: "x", data: []byte("d")}})
	ctx := runtime.BuiltinCtx{}
	if _, err := packFn(ctx, []runtime.Value{str("rar"), entries}); err == nil {
		t.Error("pack: unknown format should error")
	}
	if _, err := unpackFn(ctx, []runtime.Value{str("rar"), runtime.BytesVal([]byte("x"))}); err == nil {
		t.Error("unpack: unknown format should error")
	}
	if _, err := packFn(ctx, []runtime.Value{str("tar"), str("not a list")}); err == nil {
		t.Error("pack: non-list second argument should error")
	}
	// a list whose element is not an archive.Entry
	badList := runtime.ListVal(types.NamespacedStructType(LibraryName, "Entry"), []runtime.Value{runtime.IntVal(3)})
	if _, err := packFn(ctx, []runtime.Value{str("tar"), badList}); err == nil {
		t.Error("pack: non-Entry list element should error")
	}
	if _, err := unpackFn(ctx, []runtime.Value{str("zip"), runtime.BytesVal([]byte("not a zip file"))}); err == nil {
		t.Error("unpack: corrupt zip should error")
	}
	if _, err := unpackFn(ctx, []runtime.Value{str("tar"), str("x")}); err == nil {
		t.Error("unpack: non-bytes second argument should error")
	}
}

// The decompression cap must bound the TOTAL expansion of one unpack call,
// not each entry separately - otherwise a small archive with many entries
// each just under the cap expands to (entries x cap) bytes and OOMs on
// untrusted input. The entry count is capped for the same reason.
func TestUnpackAggregateCaps(t *testing.T) {
	lowerCaps := func(bytes int64, entries int) func() {
		ob, oe := maxDecompressed, maxEntries
		maxDecompressed, maxEntries = bytes, entries
		return func() { maxDecompressed, maxEntries = ob, oe }
	}

	// Three 600-byte entries pass a 1 KiB per-entry check but total ~1.8 KiB.
	big := make([]byte, 600)
	bomb := []entry{
		{name: "a", data: big, mtime: 1700000000},
		{name: "b", data: big, mtime: 1700000000},
		{name: "c", data: big, mtime: 1700000000},
	}
	for _, format := range []string{"tar", "zip", "tar.gz"} {
		packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), entriesVal(bomb)})
		if err != nil {
			t.Fatalf("%s pack: %v", format, err)
		}
		restore := lowerCaps(1024, 1000)
		_, err = unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), packed})
		restore()
		if err == nil || !strings.Contains(err.Error(), "limit") {
			t.Errorf("%s: want aggregate-size error, got %v", format, err)
		}
	}

	// Entry-count cap: five entries against a cap of four.
	many := make([]entry, 5)
	for i := range many {
		many[i] = entry{name: string(rune('a' + i)), data: []byte("x"), mtime: 1700000000}
	}
	for _, format := range []string{"tar", "zip"} {
		packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), entriesVal(many)})
		if err != nil {
			t.Fatalf("%s pack: %v", format, err)
		}
		restore := lowerCaps(maxDecompressed, 4)
		_, err = unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), packed})
		restore()
		if err == nil || !strings.Contains(err.Error(), "entries") {
			t.Errorf("%s: want entry-count error, got %v", format, err)
		}
	}

	// Under the caps everything still unpacks.
	packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), entriesVal(bomb)})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), packed}); err != nil {
		t.Errorf("in-budget unpack failed: %v", err)
	}
}

// TestUnpackWithCaps covers caller-set caps and the kind:"limit" contract: each
// dimension trips its own cap, a breach classifies as kind "limit", a 0 field
// takes the default, math.MAX_INT disables the cap, a negative field throws
// "runtime".
func TestUnpackWithCaps(t *testing.T) {
	opts := func(total, entryBytes, entries int64) runtime.Value {
		return runtime.NamespacedStructVal("archive", "UnpackOptions", []runtime.StructField{
			{Name: "maxTotalBytes", Value: runtime.IntVal(total)},
			{Name: "maxEntryBytes", Value: runtime.IntVal(entryBytes)},
			{Name: "maxEntries", Value: runtime.IntVal(entries)},
			{Name: "skipSpecial", Value: runtime.BoolVal(false)},
		})
	}
	es := []entry{
		{name: "a", data: make([]byte, 600), mtime: 1700000000},
		{name: "b", data: make([]byte, 600), mtime: 1700000000},
	}
	packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), entriesVal(es)})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	// Each cap trips, and the breach classifies as kind "limit".
	check := func(name string, o runtime.Value) {
		_, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), packed, o})
		if err == nil {
			t.Errorf("%s: expected a cap error", name)
			return
		}
		if kind, _, _, _, _ := runtime.ClassifyError(err); kind != "limit" {
			t.Errorf("%s: kind = %q, want limit", name, kind)
		}
	}
	check("entries", opts(0, 0, 1))
	check("per-entry", opts(0, 100, 0))
	check("total", opts(1000, 0, 0))
	// A 0 field = default, so a bare options unpacks fine.
	if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), packed, opts(0, 0, 0)}); err != nil {
		t.Errorf("default (all-zero) options should unpack: %v", err)
	}
	// math.MAX_INT disables every cap, with the defaults lowered so they
	// would trip.
	savedTotal, savedEntries := maxDecompressed, maxEntries
	maxDecompressed, maxEntries = 100, 1
	defer func() { maxDecompressed, maxEntries = savedTotal, savedEntries }()
	check("lowered defaults", opts(0, 0, 0))
	if _, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), packed, opts(math.MaxInt64, math.MaxInt64, math.MaxInt64)}); err != nil {
		t.Errorf("math.MAX_INT options should unpack: %v", err)
	}
	// A negative field is misuse ("runtime"), in every dimension.
	for i, o := range []runtime.Value{opts(-1, 0, 0), opts(0, -1, 0), opts(0, 0, -1)} {
		_, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), packed, o})
		if err == nil {
			t.Errorf("negative field %d: expected an error", i)
			continue
		}
		if kind := kindOf(err); kind != "" {
			t.Errorf("negative field %d: kind = %q, want runtime (\"\")", i, kind)
		}
	}
}

// TestTgzRefused: the format name "tgz" is refused by pack and unpack
// (with options too), naming "tar.gz".
func TestTgzRefused(t *testing.T) {
	es := []entry{{name: "a.txt", data: []byte("hi"), mtime: 1700000000}}
	packed, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar.gz"), entriesVal(es)})
	if err != nil {
		t.Fatalf("pack tar.gz: %v", err)
	}
	opts := runtime.NamespacedStructVal(LibraryName, "UnpackOptions", nil)
	for name, call := range map[string]func() error{
		"pack": func() error {
			_, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("tgz"), entriesVal(es)})
			return err
		},
		"unpack": func() error {
			_, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tgz"), packed})
			return err
		},
		"unpack with options": func() error {
			_, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("tgz"), packed, opts})
			return err
		},
	} {
		err := call()
		if err == nil || kindOf(err) != "" || !strings.Contains(err.Error(), `unknown format "tgz"; write "tar.gz"`) {
			t.Errorf("%s tgz: %v, want a runtime error naming \"tar.gz\"", name, err)
		}
	}
}

// TestCheckEntryNameDriveLetter pins the Windows drive-letter guard: a letter
// and ':' opening the name is refused on every platform, a drive-relative
// `C:foo` included; a ':' elsewhere is an ordinary character.
func TestCheckEntryNameDriveLetter(t *testing.T) {
	ok := []string{"1:1.log", "dir/a:b", "ab:c", "a.txt", "sub/x"}
	for _, n := range ok {
		if err := checkEntryName(n); err != nil {
			t.Errorf("checkEntryName(%q) = %v, want nil (legal Unix name)", n, err)
		}
	}
	bad := []string{"C:/x.txt", "c:\\x", "D:", "C:foo", "a:b.txt", "z:..", "/abs/path", "../up", "x/../../y",
		"a/b/c/d/src/../../../../PWNED.txt", "a/../b", "a\\..\\b", "x/.."}
	for _, n := range bad {
		if err := checkEntryName(n); err == nil {
			t.Errorf("checkEntryName(%q) = nil, want rejection", n)
		}
	}
}

// TestUnpackTarMasksSpecialBits pins a tar header's setuid / setgid / sticky
// and type bits must be masked to plain permission bits on unpack, matching the
// zip path, so an untrusted tar cannot yield a setuid Entry.mode.
func TestUnpackTarMasksSpecialBits(t *testing.T) {
	packed := tarWith(t, []member{{tar.Header{Name: "suid", Mode: 0o4755, Typeflag: tar.TypeReg}, "x"}})
	entries, err := unpackTar(packed, defaultUnpackCaps())
	if err != nil {
		t.Fatalf("unpackTar: %v", err)
	}
	if len(entries) != 1 || entries[0].mode != 0o755 {
		t.Fatalf("tar entry mode = 0o%o, want 0o755 (special bits stripped)", entries[0].mode)
	}
}

// A name whose cleaned form stays inside but which carries `..` segments is
// refused on unpack (and never written by pack): unpack returns names verbatim,
// so a caller that re-roots a sub-path of the name must not be handed `..`.
func TestDotDotSegmentsRefused(t *testing.T) {
	name := "a/b/c/d/src/../../../../PWNED.txt"
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
	_, _ = tw.Write([]byte("x"))
	_ = tw.Close()
	if _, err := unpackTar(buf.Bytes(), defaultUnpackCaps()); err == nil || !strings.Contains(err.Error(), "`..` path segment") {
		t.Errorf("unpackTar(%q) = %v, want a `..` segment error", name, err)
	}
	if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("tar"), entriesVal([]entry{{name: name, data: []byte("x")}})}); err == nil {
		t.Errorf("pack(%q) succeeded, want a refusal", name)
	}
}

// tarWith builds a tar from raw headers (with their data, if any).
func tarWith(t *testing.T, members []struct {
	hdr  tar.Header
	data string
}) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range members {
		h := m.hdr
		h.Size = int64(len(m.data))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(m.data)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

type member = struct {
	hdr  tar.Header
	data string
}

// A hard link resolves to the content of the member it names, rather than the
// file vanishing from the unpacked list.
func TestTarHardlinkResolves(t *testing.T) {
	b := tarWith(t, []member{
		{tar.Header{Name: "./src/hard.j", Mode: 0o644, Typeflag: tar.TypeReg}, "payload"},
		{tar.Header{Name: "src/real.j", Mode: 0o600, Typeflag: tar.TypeLink, Linkname: "src/hard.j"}, ""},
	})
	es, err := unpackTar(b, defaultUnpackCaps())
	if err != nil {
		t.Fatalf("unpackTar: %v", err)
	}
	if len(es) != 2 || es[1].name != "src/real.j" || string(es[1].data) != "payload" || es[1].mode != 0o600 {
		t.Fatalf("entries = %+v, want src/real.j carrying the linked content", es)
	}
	// A link to a member that is not in the archive (or not yet) is an error.
	dangling := tarWith(t, []member{{tar.Header{Name: "a", Typeflag: tar.TypeLink, Linkname: "missing"}, ""}})
	if _, err := unpackTar(dangling, defaultUnpackCaps()); err == nil {
		t.Error("a hard link to a missing member should error")
	}
	// Links count against the total budget like copies, so a link bomb is bounded.
	bomb := []member{{tar.Header{Name: "big", Mode: 0o644, Typeflag: tar.TypeReg}, strings.Repeat("x", 600)}}
	for i := 0; i < 3; i++ {
		bomb = append(bomb, member{tar.Header{Name: "l" + string(rune('a'+i)), Typeflag: tar.TypeLink, Linkname: "big"}, ""})
	}
	caps := defaultUnpackCaps()
	caps.total = 1500
	if _, err := unpackTar(tarWith(t, bomb), caps); err == nil {
		t.Error("hard links past the total budget should trip the cap")
	}
	// Each linked entry owns its bytes.
	es[1].data[0] = 'X'
	if string(es[0].data) != "payload" {
		t.Error("a hard-linked entry shares its target's bytes")
	}
	// A link to a member skipped as special is skipped with it.
	viaSymlink := tarWith(t, []member{
		{tar.Header{Name: "sym", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}, ""},
		{tar.Header{Name: "hard", Typeflag: tar.TypeLink, Linkname: "sym"}, ""},
		{tar.Header{Name: "real", Mode: 0o644, Typeflag: tar.TypeReg}, "x"},
	})
	skipCaps := defaultUnpackCaps()
	skipCaps.skipSpecial = true
	if es, err := unpackTar(viaSymlink, skipCaps); err != nil || len(es) != 1 || es[0].name != "real" {
		t.Errorf("link to a skipped symlink: %+v, %v; want only real", es, err)
	}
}

// pack refuses a mode with bits above the permission bits: Go's zip writer
// turns the symlink bit into a real symbolic link member, and setuid would be
// written to a tar but not to a zip.
func TestPackRefusesOtherModeBits(t *testing.T) {
	for _, format := range []string{"zip", "tar"} {
		for _, mode := range []int64{1<<27 | 0o777, 0o4755, 0o1000, -1} {
			in := entriesVal([]entry{{name: "link", data: []byte("/etc/passwd"), mode: mode}})
			if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), in}); err == nil || !strings.Contains(err.Error(), "permission bits only") {
				t.Errorf("%s, mode %#o: err = %v, want a mode refusal", format, mode, err)
			}
		}
		if got := roundtrip(t, format, []entry{{name: "s", data: []byte("x"), mode: 0o777}}); len(got) != 1 || got[0].mode != 0o777 {
			t.Errorf("%s: mode 0o777 came back as %+v", format, got)
		}
	}
}

// A name no file can have, or that would act on a terminal, is refused by pack
// and unpack; one of dots or spaces that names a file is not.
func TestUnusableNamesRefused(t *testing.T) {
	for _, name := range []string{".", "./.", ".//", "a\x00b", "a\nb", "a\rb", "\x1b[2Jx", "a\x7f"} {
		if err := checkEntryName(name); err == nil {
			t.Errorf("%q passed", name)
		}
		if strings.HasSuffix(name, "/") || strings.Contains(name, "\x00") {
			continue // no such member in a tar
		}
		b := tarWith(t, []member{{tar.Header{Name: name, Mode: 0o644, Typeflag: tar.TypeReg}, "x"}})
		if _, err := unpackTar(b, defaultUnpackCaps()); err == nil {
			t.Errorf("unpack took a member named %q", name)
		}
	}
	for _, name := range []string{"...", "a. ", ".a", "\u00e9\u4e2d", "./a"} {
		if err := checkEntryName(name); err != nil {
			t.Errorf("%q: %v", name, err)
		}
	}
}

// Symlinks, devices and FIFOs refuse the archive by default (an Entry cannot
// represent them, and dropping them silently hides that they were there), and
// are skipped when the caller opts in.
func TestSpecialEntries(t *testing.T) {
	for _, flag := range []byte{tar.TypeSymlink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo} {
		b := tarWith(t, []member{
			{tar.Header{Name: "src/link.j", Typeflag: flag, Linkname: "/etc/passwd"}, ""},
			{tar.Header{Name: "src/real.j", Mode: 0o644, Typeflag: tar.TypeReg}, "x"},
		})
		if _, err := unpackTar(b, defaultUnpackCaps()); err == nil || !strings.Contains(err.Error(), "skipSpecial") {
			t.Errorf("tar type %q: err = %v, want a refusal naming skipSpecial", flag, err)
		}
		caps := defaultUnpackCaps()
		caps.skipSpecial = true
		es, err := unpackTar(b, caps)
		if err != nil || len(es) != 1 || es[0].name != "src/real.j" {
			t.Errorf("tar type %q with skipSpecial: %+v, %v; want only src/real.j", flag, es, err)
		}
	}

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	h := &zip.FileHeader{Name: "src/link.j"}
	h.SetMode(fs.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(h)
	_, _ = w.Write([]byte("/etc/passwd"))
	h2 := &zip.FileHeader{Name: "src/real.j"}
	h2.SetMode(0o644)
	w, _ = zw.CreateHeader(h2)
	_, _ = w.Write([]byte("x"))
	_ = zw.Close()
	if _, err := unpackZip(buf.Bytes(), defaultUnpackCaps()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("zip symlink: err = %v, want a refusal (not a regular file holding the target)", err)
	}
	caps := defaultUnpackCaps()
	caps.skipSpecial = true
	es, err := unpackZip(buf.Bytes(), caps)
	if err != nil || len(es) != 1 || es[0].name != "src/real.j" {
		t.Errorf("zip symlink with skipSpecial: %+v, %v; want only src/real.j", es, err)
	}

	// The option reaches unpack through archive.UnpackOptions.
	opts := runtime.NamespacedStructVal("archive", "UnpackOptions", []runtime.StructField{
		{Name: "maxTotalBytes", Value: runtime.IntVal(0)},
		{Name: "maxEntryBytes", Value: runtime.IntVal(0)},
		{Name: "maxEntries", Value: runtime.IntVal(0)},
		{Name: "skipSpecial", Value: runtime.BoolVal(true)},
	})
	got, err := unpackFn(runtime.BuiltinCtx{}, []runtime.Value{str("zip"), runtime.BytesVal(buf.Bytes()), opts})
	if err != nil || len(got.List()) != 1 {
		t.Errorf("unpack skipSpecial: %v entries, %v", len(got.List()), err)
	}
}

// Archive-wide metadata is consumed, never a member: a pax global header (what
// `git archive` writes first, holding the commit id; its POSIX default name is
// an absolute path) and a GNU volume label. A GNU dumpdir is a directory. None
// is an Entry, and none needs skipSpecial, which keeps its meaning: a symlink
// beside them is still refused.
func TestTarMetadataHeadersConsumed(t *testing.T) {
	for _, name := range []string{"pax_global_header", "/tmp/GlobalHead.1.1"} {
		b := tarWith(t, []member{
			{tar.Header{Name: name, Typeflag: tar.TypeXGlobalHeader,
				PAXRecords: map[string]string{"comment": "6f1c0a2e"}}, ""},
			{tar.Header{Name: "vol", Typeflag: tarTypeGNUVolume, Format: tar.FormatGNU}, ""},
			{tar.Header{Name: "src/", Typeflag: tarTypeGNUDumpDir, Format: tar.FormatGNU}, "Ya.txt\x00"},
			{tar.Header{Name: "src/a.txt", Mode: 0o644, Typeflag: tar.TypeReg}, "hi"},
		})
		es, err := unpackTar(b, defaultUnpackCaps())
		if err != nil || len(es) != 1 || es[0].name != "src/a.txt" || string(es[0].data) != "hi" {
			t.Errorf("global header %q: %+v, %v; want only src/a.txt", name, es, err)
		}
	}
	b := tarWith(t, []member{
		{tar.Header{Name: "pax_global_header", Typeflag: tar.TypeXGlobalHeader,
			PAXRecords: map[string]string{"comment": "6f1c0a2e"}}, ""},
		{tar.Header{Name: "src/link.j", Typeflag: tar.TypeSymlink, Linkname: "a.txt"}, ""},
	})
	if _, err := unpackTar(b, defaultUnpackCaps()); err == nil || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("symlink after a global header: err = %v, want a refusal", err)
	}
}

// A POSIX contiguous file is a regular file.
func TestTarContiguousFileIsRegular(t *testing.T) {
	b := tarWith(t, []member{
		{tar.Header{Name: "data.bin", Mode: 0o644, Typeflag: tar.TypeCont}, "abc"},
	})
	es, err := unpackTar(b, defaultUnpackCaps())
	if err != nil || len(es) != 1 || string(es[0].data) != "abc" {
		t.Errorf("contiguous file: %+v, %v", es, err)
	}
}

// A real `git archive` tarball unpacks under the default options.
func TestGitArchiveTarball(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command(gitBin, append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return out
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("init", "-q")
	run("add", "a.txt")
	run("commit", "-qm", "x")
	tarball := run("archive", "HEAD")
	if !bytes.Contains(tarball, []byte("pax_global_header")) {
		t.Fatal("git archive wrote no pax global header; the test proves nothing")
	}
	es, err := unpackTar(tarball, defaultUnpackCaps())
	if err != nil || len(es) != 1 || es[0].name != "a.txt" || string(es[0].data) != "hi" {
		t.Errorf("git archive: %+v, %v; want a.txt", es, err)
	}
}

// A zip mtime outside zip's 32-bit unsigned time field is refused, not stored
// as another time (-1 came back as 4294967295); tar keeps it.
func TestZipMtimeOutOfRange(t *testing.T) {
	for _, m := range []int64{-1, 1 << 32} {
		in := []entry{{name: "a", data: []byte("x"), mode: 0o644, mtime: m}}
		if _, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str("zip"), entriesVal(in)}); err == nil {
			t.Errorf("zip mtime %d: packed, want an error", m)
		}
		if back := roundtrip(t, "tar", in); back[0].mtime != m {
			t.Errorf("tar mtime %d came back as %d", m, back[0].mtime)
		}
	}
	in := []entry{{name: "a", data: []byte("x"), mode: 0o644, mtime: 1<<32 - 1}}
	if back := roundtrip(t, "zip", in); back[0].mtime != 1<<32-1 {
		t.Errorf("zip max mtime came back as %d", back[0].mtime)
	}
}

// archive.unpack takes its archive.UnpackOptions as an optional last
// argument: empty options are the plain call, another type and one argument
// more are refused naming archive.unpack.
func TestUnpackOptionalOptions(t *testing.T) {
	ctx := runtime.BuiltinCtx{}
	es := []entry{{name: "a", data: []byte("hello"), mtime: 1700000000}}
	packed, err := packFn(ctx, []runtime.Value{str("tar"), entriesVal(es)})
	if err != nil {
		t.Fatalf("pack: %v", err)
	}
	empty := runtime.NamespacedStructVal(LibraryName, "UnpackOptions", nil)
	plain, err := unpackFn(ctx, []runtime.Value{str("tar"), packed})
	if err != nil {
		t.Fatal(err)
	}
	got, err := unpackFn(ctx, []runtime.Value{str("tar"), packed, empty})
	if err != nil || !got.Equal(plain) {
		t.Errorf("unpack with empty options: %v, %v; want the plain unpack's entries", got, err)
	}
	for _, c := range []struct {
		fn   runtime.Builtin
		args []runtime.Value
		want string
	}{
		{unpackFn, []runtime.Value{str("tar"), packed, runtime.IntVal(5)}, "archive.unpack: options must be an archive.UnpackOptions, got int"},
		{unpackFn, []runtime.Value{str("tar"), packed, empty, empty}, "archive.unpack expects 2 or 3 arguments"},
		{unpackFn, []runtime.Value{str("tar"), packed, runtime.NamespacedStructVal(LibraryName, "UnpackOptions", []runtime.StructField{{Name: "maxEntries", Value: runtime.IntVal(-1)}})}, "archive.unpack: maxEntries must be 0"},
	} {
		if _, err := c.fn(ctx, c.args); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("got %v, want %q", err, c.want)
		}
	}
}

// A name ending in "/" is a directory, which unpack would drop.
func TestPackRefusesDirectoryNames(t *testing.T) {
	for _, format := range []string{"zip", "tar", "tar.gz"} {
		for _, e := range []entry{{name: "dir/"}, {name: "a/b/", data: []byte("x")}, {name: "dir/", stored: format == "zip"}} {
			_, err := packFn(runtime.BuiltinCtx{}, []runtime.Value{str(format), entriesVal([]entry{e})})
			if err == nil || !strings.Contains(err.Error(), "names a directory") {
				t.Errorf("%s %q: err = %v, want a directory refusal", format, e.name, err)
			}
		}
	}
}
