// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

// Package archivelib is the `archive` library: tar / zip container read and
// write over `bytes`, value-semantic (no `fs` dependency). It shares the
// `pack` / `unpack` verbs with `compress` - byte streams there, file bundles
// here - with the container format a string first argument (`"tar"` / `"zip"`
// / `"tar.gz"`). A bundle is a `list of archive.Entry`, each a regular file.
// Backed by Go's archive/tar + archive/zip (TinyGo-clean).
package archivelib

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math"
	"path"
	"strings"
	stdtime "time"

	"jennifer-lang.dev/jennifer/internal/dataerr"
	"jennifer-lang.dev/jennifer/internal/limits"
	"jennifer-lang.dev/jennifer/internal/runtime"
	"jennifer-lang.dev/jennifer/internal/types"
)

// maxDecompressed / maxEntries are the DEFAULT caps for archive.unpack: the total
// decompressed payload summed across all entries, and the member count. A small
// "zip bomb" cannot expand past them (a per-entry cap alone would still let N
// entries expand to N times it). Vars (not consts) so tests can lower them;
// archive.UnpackOptions lets a caller set its own. Exceeding any cap raises a
// catchable Error{kind: "limit"} - resource exhaustion, distinct from a "runtime"
// bug - so a caller can tell "the archive was too big" from "something broke".
// The total default is limits.MaxAllocBytes (256 MiB, 32 MiB on jennifer-tiny).
var (
	maxDecompressed int64 = limits.MaxAllocBytes
	maxEntries            = 65536
)

// unpackCaps bounds one unpack call: total decompressed bytes, per-entry bytes,
// and entry count. A zero field in any dimension means "no limit" for it.
// skipSpecial drops a symlink / device / FIFO member instead of refusing the
// archive (the default refuses, so a dropped member is never silent).
type unpackCaps struct {
	total       int64
	entryBytes  int64
	entries     int
	skipSpecial bool
}

// defaultUnpackCaps reads the package defaults (which tests may lower). The
// per-entry default equals the total, so the default path adds no restriction
// beyond what archive.unpack already enforced.
func defaultUnpackCaps() unpackCaps {
	return unpackCaps{total: maxDecompressed, entryBytes: maxDecompressed, entries: maxEntries}
}

// capError marks a cap-exceeded (resource-exhaustion) failure so the builtin
// boundary can surface it as Error{kind: "limit"} rather than a generic runtime
// error. Other decode failures stay ordinary errors.
type capError struct{ msg string }

func (e *capError) Error() string { return e.msg }

// totalBudget is the byte budget the members of one unpack share: the total cap,
// or -1 for no cap. It is counted down, so 0 means used up, not unlimited.
func (c unpackCaps) totalBudget() int64 {
	if c.total <= 0 {
		return -1
	}
	return c.total
}

// readCapped reads r fully, bounded by both the per-entry cap (caps.entryBytes,
// 0 = unlimited) and the shared cross-entry budget (*budget, see totalBudget:
// negative = unlimited, 0 = used up). On success it deducts the bytes read from *budget so the total spans
// the whole call. A cap breach is a *capError. size is the member's declared
// size (-1 unknown): the buffer is allocated at that size up to the read ceiling,
// so a large member is read without the doubling copies of io.ReadAll. The
// declared size only sizes the buffer; the bytes actually read are what count.
func readCapped(r io.Reader, budget *int64, caps unpackCaps, size int64) ([]byte, error) {
	// Read ceiling: the tighter of the remaining total budget and the per-entry
	// cap (-1 = unlimited).
	limit := int64(-1)
	if *budget >= 0 {
		limit = *budget
	}
	if caps.entryBytes > 0 && (limit < 0 || caps.entryBytes < limit) {
		limit = caps.entryBytes
	}
	var (
		data []byte
		err  error
	)
	if size > 0 {
		n := size
		if limit >= 0 && n > limit {
			n = limit // the read below finds the excess and reports the cap
		}
		if limit < 0 && n > limits.MaxAllocBytes {
			n = limits.MaxAllocBytes // unlimited: grow past it only as data arrives
		}
		if n > int64(math.MaxInt) {
			// Only on a 32-bit int, where make panics on such a length: a
			// caller-set cap past 2 GiB pre-sizes as an unlimited one does.
			n = limits.MaxAllocBytes
		}
		data = make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			return nil, err
		}
		if limit >= 0 {
			limit -= n
		}
	}
	var rest []byte
	if limit < 0 {
		rest, err = io.ReadAll(r)
	} else {
		// Saturating +1: a MaxInt64 cap must not wrap to "read nothing".
		rest, err = io.ReadAll(io.LimitReader(r, limits.LimitPlusOne(limit)))
	}
	if err != nil {
		return nil, err
	}
	if data == nil {
		data = rest
	} else if len(rest) > 0 {
		data = append(data, rest...)
	}
	if caps.entryBytes > 0 && int64(len(data)) > caps.entryBytes {
		return nil, &capError{fmt.Sprintf("an archive entry exceeds the %d-byte per-entry limit", caps.entryBytes)}
	}
	if *budget >= 0 && int64(len(data)) > *budget {
		return nil, &capError{fmt.Sprintf("total decompressed size exceeds the %d-byte limit", caps.total)}
	}
	if *budget >= 0 {
		*budget -= int64(len(data))
	}
	return data, nil
}

// LibraryName is the namespace prefix (`archive.`) and the `use` name.
const LibraryName = "archive"

// dataKind is the error kind for an archive unpack cannot read: a corrupt or
// truncated bundle, an unsafe member name, a member an Entry cannot
// represent. Misuse (wrong arguments, an unknown format, an entry pack
// refuses) stays "runtime".
const dataKind = "archive"

// formatList is the rendered known-format string for error messages.
const formatList = `"tar", "zip", "tar.gz"`

// unknownFormat is the error for a format name pack and unpack do not know;
// "tgz" names its replacement "tar.gz".
func unknownFormat(format string) string {
	if format == "tgz" {
		return `unknown format "tgz"; write "tar.gz"`
	}
	return fmt.Sprintf("unknown format %q; known: %s", format, formatList)
}

// defaultMode is Entry.mode's declared default (0o644); an explicit 0 is
// mode 0.
const defaultMode = 0o644

// entry is the Go-side view of one archive member.
type entry struct {
	name  string
	data  []byte
	mode  int64
	mtime int64 // unix seconds
	// stored: a zip member written (or found) without compression. pack
	// writes it with no extra field and no data descriptor, so its data
	// starts right after its name, where ODF and EPUB want `mimetype`.
	stored bool
}

// Install registers the archive surface.
func Install(in runtime.Registry) {
	in.RegisterNamespacedStruct(LibraryName, "Entry", []types.Field{
		{Name: "name", Type: types.PrimitiveType(types.TypeString)},
		{Name: "data", Type: types.PrimitiveType(types.TypeBytes)},
		{Name: "mode", Type: types.PrimitiveType(types.TypeInt), Default: "0o644"},
		{Name: "mtime", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "stored", Type: types.PrimitiveType(types.TypeBool)},
	})
	// Caps for unpack's options: a 0 field takes the default, a positive field sets
	// it, math.MAX_INT disables it, a negative field throws. The zero value is
	// all defaults, so a bare `archive.UnpackOptions{}` behaves like
	// archive.unpack.
	in.RegisterNamespacedStruct(LibraryName, "UnpackOptions", []types.Field{
		{Name: "maxTotalBytes", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxEntryBytes", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "maxEntries", Type: types.PrimitiveType(types.TypeInt)},
		{Name: "skipSpecial", Type: types.PrimitiveType(types.TypeBool)},
	})
	in.RegisterNamespacedOwned(LibraryName, "pack", packFn)
	in.RegisterNamespacedOwned(LibraryName, "unpack", unpackFn)
}

// makeEntry builds the Jennifer-side `archive.Entry` value.
func makeEntry(e entry) runtime.Value {
	return runtime.NamespacedStructVal(LibraryName, "Entry", []runtime.StructField{
		{Name: "name", Value: runtime.StringVal(e.name)},
		{Name: "data", Value: runtime.BytesVal(e.data)},
		{Name: "mode", Value: runtime.IntVal(e.mode)},
		{Name: "mtime", Value: runtime.IntVal(e.mtime)},
		{Name: "stored", Value: runtime.BoolVal(e.stored)},
	})
}

// extractEntry pulls the fields out of an `archive.Entry`.
func extractEntry(idx int, v runtime.Value) (entry, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "Entry" {
		return entry{}, fmt.Errorf("archive.pack: entry %d must be an archive.Entry, got %s", idx, v.Kind)
	}
	// A struct built without the mode field takes the declared default.
	e := entry{mode: defaultMode}
	for _, f := range v.Fields() {
		switch f.Name {
		case "name":
			if f.Value.Kind != runtime.KindString {
				return entry{}, fmt.Errorf("archive.pack: entry %d name must be string, got %s", idx, f.Value.Kind)
			}
			e.name = f.Value.Str()
		case "data":
			if f.Value.Kind != runtime.KindBytes {
				return entry{}, fmt.Errorf("archive.pack: entry %d data must be bytes, got %s", idx, f.Value.Kind)
			}
			e.data = f.Value.Bytes()
		case "mode":
			if f.Value.Kind != runtime.KindInt {
				return entry{}, fmt.Errorf("archive.pack: entry %d mode must be int, got %s", idx, f.Value.Kind)
			}
			e.mode = f.Value.Int()
		case "mtime":
			if f.Value.Kind != runtime.KindInt {
				return entry{}, fmt.Errorf("archive.pack: entry %d mtime must be int, got %s", idx, f.Value.Kind)
			}
			e.mtime = f.Value.Int()
		case "stored":
			if f.Value.Kind != runtime.KindBool {
				return entry{}, fmt.Errorf("archive.pack: entry %d stored must be bool, got %s", idx, f.Value.Kind)
			}
			e.stored = f.Value.Bool()
		}
	}
	return e, nil
}

func packFn(_ runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("archive.pack expects 2 arguments (format, entries), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("archive.pack: format must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindList {
		return runtime.Null(), fmt.Errorf("archive.pack: second argument must be a list of archive.Entry, got %s", args[1].Kind)
	}
	entries := make([]entry, 0, len(args[1].List()))
	packed := map[string]bool{}
	for i, ev := range args[1].List() {
		e, err := extractEntry(i, ev)
		if err != nil {
			return runtime.Null(), err
		}
		// Refuse to write a member unpack would refuse to read, so pack never
		// produces an archive that is unsafe (or impossible) to extract.
		if err := checkEntryName(e.name); err != nil {
			return runtime.Null(), fmt.Errorf("archive.pack: %v", err)
		}
		// A trailing "/" names a directory, which unpack skips.
		if strings.HasSuffix(e.name, "/") {
			return runtime.Null(), fmt.Errorf("archive.pack: archive entry %q names a directory; pack only its files", e.name)
		}
		if packed[memberKey(e.name)] {
			return runtime.Null(), fmt.Errorf("archive.pack: archive entry %q appears more than once", e.name)
		}
		packed[memberKey(e.name)] = true
		// Permission bits only: a higher bit is a file type to Go's archive
		// writers (a zip member with the symlink bit is written as a symlink).
		// Setuid, setgid and sticky are refused as unpack drops them, and as
		// fs.FileMode would lose them in a zip but not in a tar.
		if e.mode < 0 || e.mode > 0o777 {
			return runtime.Null(), fmt.Errorf("archive.pack: entry %q has mode %#o; a mode holds permission bits only (0 to 0o777)", e.name, e.mode)
		}
		entries = append(entries, e)
	}
	var (
		out []byte
		err error
	)
	switch args[0].Str() {
	case "tar":
		out, err = packTar(entries)
	case "zip":
		out, err = packZip(entries)
	case "tar.gz":
		var raw []byte
		if raw, err = packTar(entries); err == nil {
			out, err = gzipBytes(raw)
		}
	default:
		return runtime.Null(), fmt.Errorf("archive.pack: %s", unknownFormat(args[0].Str()))
	}
	if err != nil {
		return runtime.Null(), fmt.Errorf("archive.pack: %v", err)
	}
	return runtime.BytesVal(out), nil
}

// unpackFn implements `archive.unpack(format, bytes[, archive.UnpackOptions])`:
// under the default caps without options, with them as unpackOptsFn reads them.
func unpackFn(ctx runtime.BuiltinCtx, args []runtime.Value) (runtime.Value, error) {
	if len(args) == 3 {
		return unpackOptsFn(ctx, "archive.unpack", args)
	}
	if len(args) != 2 {
		return runtime.Null(), fmt.Errorf("archive.unpack expects 2 or 3 arguments (format, bytes[, archive.UnpackOptions]), got %d", len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("archive.unpack: format must be string, got %s", args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("archive.unpack: second argument must be bytes, got %s", args[1].Kind)
	}
	entries, err := unpackBytes(args[1].Bytes(), args[0].Str(), defaultUnpackCaps())
	return finishUnpack(ctx, "archive.unpack", entries, err)
}

// unpackOptsFn is unpack with caller-set caps, errors naming fn. A 0 option
// field takes the default cap; math.MAX_INT disables that cap (for a trusted
// archive); a negative field throws. Exceeding a cap raises
// Error{kind: "limit"}.
func unpackOptsFn(ctx runtime.BuiltinCtx, fn string, args []runtime.Value) (runtime.Value, error) {
	if len(args) != 3 {
		return runtime.Null(), fmt.Errorf("%s expects 3 arguments (format, bytes, archive.UnpackOptions), got %d", fn, len(args))
	}
	if args[0].Kind != runtime.KindString {
		return runtime.Null(), fmt.Errorf("%s: format must be string, got %s", fn, args[0].Kind)
	}
	if args[1].Kind != runtime.KindBytes {
		return runtime.Null(), fmt.Errorf("%s: second argument must be bytes, got %s", fn, args[1].Kind)
	}
	caps, err := capsFromOptions(fn, args[2])
	if err != nil {
		return runtime.Null(), err
	}
	entries, derr := unpackBytes(args[1].Bytes(), args[0].Str(), caps)
	return finishUnpack(ctx, fn, entries, derr)
}

// unpackBytes decodes a bundle in the given format under the given caps. A
// failure is a *capError, a data error (kind "archive") for a bad archive, or
// a plain error for an unknown format.
func unpackBytes(b []byte, format string, caps unpackCaps) ([]entry, error) {
	switch format {
	case "tar":
		entries, err := unpackTar(b, caps)
		return entries, asData(err)
	case "zip":
		entries, err := unpackZip(b, caps)
		return entries, asData(err)
	case "tar.gz":
		// Stream the gzip output into the tar reader rather than materialising
		// the whole tar stream first (that doubled peak memory).
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			return nil, asData(err)
		}
		defer zr.Close()
		entries, err := unpackTarStream(&cappedReader{r: zr, left: caps.total, total: caps.total}, caps, expansionCeiling(int64(len(b)), maxDeflateRatio))
		return entries, asData(err)
	default:
		return nil, errors.New(unknownFormat(format))
	}
}

// asData classifies an unpack failure as a data error (kind "archive"),
// leaving a cap breach (*capError) to finishUnpack.
func asData(err error) error {
	var ce *capError
	if err == nil || errors.As(err, &ce) {
		return err
	}
	return dataerr.Wrap(dataKind, err)
}

// finishUnpack renders the decoded entries as a `list of archive.Entry`, or turns
// a failure into an error - a cap breach (*capError) into a catchable
// Error{kind: "limit"} anchored at the call site, any other failure into an
// error that keeps its kind (a bad archive "archive", misuse "runtime").
func finishUnpack(ctx runtime.BuiltinCtx, fnName string, entries []entry, err error) (runtime.Value, error) {
	if err != nil {
		var ce *capError
		if errors.As(err, &ce) {
			return runtime.Null(), runtime.RaiseError("limit", fnName+": "+ce.msg, ctx.File, ctx.Line, ctx.Col)
		}
		return runtime.Null(), fmt.Errorf("%s: %w", fnName, err)
	}
	out := make([]runtime.Value, len(entries))
	for i, e := range entries {
		out[i] = makeEntry(e)
	}
	return runtime.ListVal(types.NamespacedStructType(LibraryName, "Entry"), out), nil
}

// capsFromOptions reads an archive.UnpackOptions into unpackCaps: a 0 field takes
// the default, math.MAX_INT is unlimited, another positive field is that cap, a
// negative field is an error.
func capsFromOptions(fn string, v runtime.Value) (unpackCaps, error) {
	if v.Kind != runtime.KindStruct || v.StructNS() != LibraryName || v.StructName() != "UnpackOptions" {
		return unpackCaps{}, fmt.Errorf("%s: options must be an archive.UnpackOptions, got %s", fn, v.Kind)
	}
	def := defaultUnpackCaps()
	caps := def
	for _, f := range v.Fields() {
		var err error
		switch f.Name {
		case "maxTotalBytes":
			caps.total, err = capFromOpt(fn, f.Name, f.Value.Int(), def.total)
		case "maxEntryBytes":
			caps.entryBytes, err = capFromOpt(fn, f.Name, f.Value.Int(), def.entryBytes)
		case "maxEntries":
			var n int64
			n, err = capFromOpt(fn, f.Name, f.Value.Int(), int64(def.entries))
			caps.entries = int(min(n, math.MaxInt))
		case "skipSpecial":
			caps.skipSpecial = f.Value.Bool()
		}
		if err != nil {
			return unpackCaps{}, err
		}
	}
	return caps, nil
}

// capFromOpt maps a UnpackOptions field: 0 -> the default, math.MAX_INT ->
// unlimited (internal 0), another positive value -> that value, a negative
// value -> an error.
func capFromOpt(fn, name string, v, def int64) (int64, error) {
	switch {
	case v == 0:
		return def, nil
	case v == math.MaxInt64:
		return 0, nil
	case v < 0:
		return 0, fmt.Errorf("%s: %s must be 0 (the default), positive, or math.MAX_INT (no cap), got %d", fn, name, v)
	default:
		return v, nil
	}
}

func packTar(entries []entry) ([]byte, error) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		hdr := &tar.Header{
			Name:     e.name,
			Mode:     e.mode,
			Size:     int64(len(e.data)),
			ModTime:  stdtime.Unix(e.mtime, 0).UTC(),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return nil, err
		}
		if _, err := tw.Write(e.data); err != nil {
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// hasDriveLetter reports whether s begins with a Windows drive reference: an
// ASCII letter and a `:`. That includes a drive-relative name (`C:foo`, which
// Windows resolves against drive C's current directory, outside any
// extraction root), so a Unix name like `a:b.txt` is refused too, on every
// platform: the same archive must unpack the same everywhere.
func hasDriveLetter(s string) bool {
	if len(s) < 2 || s[1] != ':' {
		return false
	}
	c := s[0]
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
}

// checkEntryName rejects a member whose name could escape an extraction
// directory: an absolute path, or any `..` segment. Archive paths are
// slash-separated by spec; backslashes are normalized so a Windows-style
// `..\\x` is caught too. A `..` segment is refused even when the cleaned path
// stays inside (`a/../b`), because unpack returns the name verbatim: a caller
// that re-roots a sub-path of it (strip a wrapper directory, keep what follows
// `src/`) would otherwise turn `a/b/src/../../../x` into a write outside its
// target. The library never touches the filesystem, but the obvious extraction
// loop (fs.write(dir + "/" + name)) is the zip-slip hole, so it is closed at the
// decode source. A name no extraction could use, or that is unsafe to print, is
// refused too.
func checkEntryName(name string) error {
	if name == "" {
		return fmt.Errorf("archive entry has an empty name")
	}
	// Entry.name is a string, and a Jennifer string is UTF-8.
	if off := limits.InvalidUTF8At(name); off >= 0 {
		return fmt.Errorf("archive entry name %q is not valid UTF-8 at byte %d", name, off)
	}
	// No file system takes a NUL, and a line break or an escape sequence would
	// reach the log or terminal of a program that prints the name.
	for i := 0; i < len(name); i++ {
		if name[i] < 0x20 || name[i] == 0x7f {
			return fmt.Errorf("archive entry name %q has a control character at byte %d", name, i)
		}
	}
	if memberKey(name) == "." {
		return fmt.Errorf("archive entry %q names the extraction directory itself", name)
	}
	norm := strings.ReplaceAll(name, "\\", "/")
	if strings.HasPrefix(norm, "/") {
		return fmt.Errorf("archive entry %q has an absolute path", name)
	}
	if hasDriveLetter(norm) {
		return fmt.Errorf("archive entry %q starts with a drive letter", name)
	}
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return fmt.Errorf("archive entry %q has a `..` path segment", name)
		}
	}
	return nil
}

// specialError reports a member that is not a regular file or a directory - a
// symlink, device, FIFO or socket. It has no content an Entry could carry, and
// dropping it silently would hide that the archive held it, so unpack refuses
// unless the caller opted into skipping via UnpackOptions.skipSpecial.
func specialError(name, what string) error {
	return fmt.Errorf("archive entry %q is a %s, which an archive.Entry cannot represent; "+
		"pass archive.UnpackOptions{skipSpecial: true, ...} to archive.unpack to skip such entries", name, what)
}

// GNU tar header types archive/tar has no constant for.
const (
	tarTypeGNUDumpDir = 'D' // a directory, carrying a listing of its names
	tarTypeGNUVolume  = 'V' // the archive's volume label
)

// tarSkipped reports a header unpack consumes without yielding an Entry: a
// directory (implied by the member paths), or archive-wide metadata that is no
// member at all - a pax global header (`git archive` writes one first, holding
// the commit id) or a GNU volume label. It is checked before the member name,
// since a global header's POSIX default name is an absolute path.
func tarSkipped(flag byte) bool {
	switch flag {
	case tar.TypeDir, tarTypeGNUDumpDir, tar.TypeXGlobalHeader, tarTypeGNUVolume:
		return true
	}
	return false
}

// tarSpecialKind names a tar member type that maps to no Entry, or "" for one
// that does: a regular file (including the POSIX contiguous-file type and an
// old-style GNU sparse file, whose content archive/tar expands) or a hard link.
func tarSpecialKind(flag byte) string {
	switch flag {
	case tar.TypeReg, tar.TypeLink, tar.TypeCont, tar.TypeGNUSparse:
		return ""
	case tar.TypeSymlink:
		return "symbolic link"
	case tar.TypeChar:
		return "character device"
	case tar.TypeBlock:
		return "block device"
	case tar.TypeFifo:
		return "FIFO"
	default:
		return fmt.Sprintf("member of unsupported tar type %q", flag)
	}
}

func unpackTar(b []byte, caps unpackCaps) ([]entry, error) {
	return unpackTarStream(bytes.NewReader(b), caps, int64(len(b)))
}

// unpackTarStream decodes a tar stream under caps. ceiling bounds the bytes
// the stream can hold at all, so a member's declared size sizes its buffer
// only up to what the input could really carry.
//
// The stream must end with the end-of-archive marker (two zero blocks),
// followed by nothing but NUL record padding; it is read to its end, so a
// tar.gz's gzip trailer (CRC-32 and size) is verified and bytes after the
// gzip member are refused.
func unpackTarStream(src io.Reader, caps unpackCaps, ceiling int64) ([]entry, error) {
	er := &eofReader{r: src}
	entries, err := unpackTarMembers(er, caps, ceiling)
	if err != nil {
		return nil, err
	}
	if er.atEOF {
		return nil, errors.New("tar stream is truncated: it ends without the end-of-archive marker")
	}
	if err := checkTarTail(er); err != nil {
		return nil, err
	}
	return entries, nil
}

// eofReader records whether a read hit the end of the stream with no data:
// the tar reader ends a stream that stops at a member boundary as cleanly as
// one that carries the end-of-archive marker.
type eofReader struct {
	r     io.Reader
	atEOF bool
}

func (e *eofReader) Read(p []byte) (int, error) {
	n, err := e.r.Read(p)
	if n == 0 && err == io.EOF {
		e.atEOF = true
	}
	return n, err
}

// checkTarTail reads what follows the end-of-archive marker to the end:
// only NUL padding (tar pads to its record size) may follow. A gzip error
// here is a bad trailer or bytes after the gzip member.
func checkTarTail(r io.Reader) error {
	var buf [32 * 1024]byte
	for {
		n, err := r.Read(buf[:])
		for _, b := range buf[:n] {
			if b != 0 {
				return errors.New("tar stream has data after the end-of-archive marker")
			}
		}
		switch {
		case err == io.EOF:
			return nil
		case errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, gzip.ErrHeader):
			return errors.New("the gzip data ends inside a stream: truncated, or followed by bytes that are not another gzip stream")
		case err != nil:
			return err
		}
	}
}

// unpackTarMembers reads the members up to the end-of-archive marker.
func unpackTarMembers(src io.Reader, caps unpackCaps, ceiling int64) ([]entry, error) {
	tr := tar.NewReader(src)
	var entries []entry
	// byName maps a regular member's name to its index in entries, so a hardlink
	// (which names an earlier member instead of carrying data) resolves to that
	// member's content rather than vanishing.
	byName := map[string]int{}
	skipped := map[string]bool{} // members dropped by skipSpecial
	budget := caps.totalBudget()
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if tarSkipped(hdr.Typeflag) {
			continue
		}
		if err := checkEntryName(hdr.Name); err != nil {
			return nil, err
		}
		if kind := tarSpecialKind(hdr.Typeflag); kind != "" {
			if caps.skipSpecial {
				skipped[memberKey(hdr.Name)] = true
				continue
			}
			return nil, specialError(hdr.Name, kind)
		}
		// A hard link to a member skipped as special is skipped with it.
		if hdr.Typeflag == tar.TypeLink && skipped[memberKey(hdr.Linkname)] {
			skipped[memberKey(hdr.Name)] = true
			continue
		}
		if caps.entries > 0 && len(entries) >= caps.entries {
			return nil, &capError{fmt.Sprintf("archive holds more than %d entries", caps.entries)}
		}
		var data []byte
		if hdr.Typeflag == tar.TypeLink {
			idx, ok := byName[memberKey(hdr.Linkname)]
			if !ok {
				return nil, fmt.Errorf("archive entry %q is a hard link to %q, which is not an earlier regular file in the archive", hdr.Name, hdr.Linkname)
			}
			// Charge the linked content against the budget like a real copy: every
			// Entry owns its bytes (the copy below), so N links to one big member
			// cost N times its size (a link bomb otherwise skirts the total cap).
			src := entries[idx].data
			if caps.entryBytes > 0 && int64(len(src)) > caps.entryBytes {
				return nil, &capError{fmt.Sprintf("an archive entry exceeds the %d-byte per-entry limit", caps.entryBytes)}
			}
			if budget >= 0 {
				if int64(len(src)) > budget {
					return nil, &capError{fmt.Sprintf("total decompressed size exceeds the %d-byte limit", caps.total)}
				}
				budget -= int64(len(src))
			}
			data = append([]byte(nil), src...)
		} else if data, err = readCapped(tr, &budget, caps, min(hdr.Size, ceiling)); err != nil {
			return nil, err
		}
		// One member per name (`a.txt` and `./a.txt` are one): an extraction
		// loop writing each entry would let the last one win silently.
		if _, dup := byName[memberKey(hdr.Name)]; dup {
			return nil, fmt.Errorf("archive entry %q appears more than once", hdr.Name)
		}
		byName[memberKey(hdr.Name)] = len(entries)
		// Mask to permission bits (0o777) like the zip path (f.Mode().Perm()): a
		// tar header carries setuid / setgid / sticky and file-type bits verbatim,
		// and Entry.mode is documented as plain permission bits. Dropping the
		// special bits keeps an untrusted archive from yielding a setuid mode an
		// extraction loop would then fs.chmod onto disk.
		entries = append(entries, entry{name: hdr.Name, data: data, mode: hdr.Mode & 0o777, mtime: hdr.ModTime.Unix()})
	}
	return entries, nil
}

func packZip(entries []entry) ([]byte, error) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		if e.stored {
			if err := packStored(zw, e); err != nil {
				return nil, err
			}
			continue
		}
		// zip stores the time as 32-bit unsigned seconds (the extended
		// timestamp field); a value outside would come back as another time.
		if e.mtime < 0 || e.mtime > math.MaxUint32 {
			return nil, fmt.Errorf("archive.pack: zip entry %q: mtime %d does not fit zip's time field (0 to %d)", e.name, e.mtime, uint32(math.MaxUint32))
		}
		// Modified stays zero, so CreateHeader adds no timestamp of its own:
		// it would fill the MS-DOS fields from any time, wrapping a pre-1980
		// one (mtime 0 read as 2098 by readers that use those fields).
		hdr := &zip.FileHeader{Name: e.name, Method: zip.Deflate}
		if e.mtime != 0 {
			hdr.ModifiedDate, hdr.ModifiedTime = dosTime(e.mtime)
			hdr.Extra = extTime(e.mtime)
		}
		hdr.SetMode(fs.FileMode(e.mode))
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			return nil, err
		}
		if _, err := w.Write(e.data); err != nil {
			return nil, err
		}
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DOS time bounds: a stored member keeps its mtime in the MS-DOS date and
// time fields, which hold 1980-01-01 to 2107-12-31 in two-second steps.
var (
	dosFirst = stdtime.Date(1980, 1, 1, 0, 0, 0, 0, stdtime.UTC).Unix()
	dosLast  = stdtime.Date(2107, 12, 31, 23, 59, 58, 0, stdtime.UTC).Unix()
)

// packStored writes one uncompressed member through CreateRaw. CreateHeader
// would add an extended-timestamp extra field and a data descriptor; ODF
// and EPUB forbid both on their `mimetype` member, whose content must sit at
// offset 30 + len(name) for a magic-byte sniffer. The mtime goes into the
// MS-DOS fields instead: 0 as the all-zero date (read back as 0), anything
// else within 1980 to 2107, rounded down to an even second.
func packStored(zw *zip.Writer, e entry) error {
	hdr := &zip.FileHeader{
		Name:               e.name,
		Method:             zip.Store,
		CRC32:              crc32.ChecksumIEEE(e.data),
		CompressedSize64:   uint64(len(e.data)),
		UncompressedSize64: uint64(len(e.data)),
	}
	if e.mtime != 0 {
		if e.mtime < dosFirst || e.mtime > dosLast+1 {
			return fmt.Errorf("stored zip entry %q: mtime %d is outside the MS-DOS time field (0, or %d to %d)", e.name, e.mtime, dosFirst, dosLast+1)
		}
		hdr.ModifiedDate, hdr.ModifiedTime = dosTime(e.mtime)
	}
	hdr.SetMode(fs.FileMode(e.mode))
	if !isASCII(e.name) {
		hdr.Flags |= 0x800 // the name is UTF-8 (checkEntryName ensured it)
	}
	w, err := zw.CreateRaw(hdr)
	if err != nil {
		return err
	}
	_, err = w.Write(e.data)
	return err
}

// dosTime is mtime in the MS-DOS date and time fields (UTC, rounded down to
// an even second), or both zero when it falls outside 1980 to 2107.
func dosTime(mtime int64) (date, tm uint16) {
	if mtime < dosFirst || mtime > dosLast+1 {
		return 0, 0
	}
	t := stdtime.Unix(mtime, 0).UTC()
	return uint16(t.Day() + int(t.Month())<<5 + (t.Year()-1980)<<9),
		uint16(t.Second()/2 + t.Minute()<<5 + t.Hour()<<11)
}

// extTime is an extended-timestamp extra field (Info-ZIP "UT") holding the
// modification time, the exact mtime Go's reader prefers.
func extTime(mtime int64) []byte {
	b := []byte{0x55, 0x54, 5, 0, 1, 0, 0, 0, 0}
	binary.LittleEndian.PutUint32(b[5:], uint32(mtime))
	return b
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// zipMtime is a member's mtime in unix seconds. A member with no timestamp
// extra field and an all-zero MS-DOS date and time (how pack writes mtime 0)
// reads as 0, not as the 1979-11-30 the zero fields would decode to.
func zipMtime(f *zip.File) int64 {
	if f.ModifiedDate == 0 && f.ModifiedTime == 0 && !hasExtTime(f.Extra) {
		return 0
	}
	return f.Modified.Unix()
}

// hasExtTime reports whether an extra field block holds a timestamp record
// (extended timestamp, NTFS or Info-ZIP Unix), which Go's reader prefers
// over the MS-DOS fields.
func hasExtTime(extra []byte) bool {
	for len(extra) >= 4 {
		id := uint16(extra[0]) | uint16(extra[1])<<8
		n := int(uint16(extra[2]) | uint16(extra[3])<<8)
		switch id {
		case 0x5455, 0x000a, 0x5855:
			return true
		}
		if 4+n > len(extra) {
			return false
		}
		extra = extra[4+n:]
	}
	return false
}

// zipRecords counts the records of a zip's central directory, up to `most` + 1,
// by hopping from header to header. It starts at both places a reader may: the
// directory's size before its end, and its recorded offset. 0 when there is no
// directory to be found; zip.NewReader then reports what is wrong.
func zipRecords(b []byte, most int) int {
	const endLen, headLen = 22, 46
	le := binary.LittleEndian
	end := -1
	for i := len(b) - endLen; i >= 0 && i >= len(b)-65*1024; i-- {
		if le.Uint32(b[i:]) == 0x06054b50 && i+endLen+int(le.Uint16(b[i+20:])) <= len(b) {
			end = i
			break
		}
	}
	if end < 0 {
		return 0
	}
	size, offset, dirEnd := uint64(le.Uint32(b[end+12:])), uint64(le.Uint32(b[end+16:])), uint64(end)
	// A zip64 locator before the end record names the zip64 end record.
	if loc := end - 20; loc >= 0 && le.Uint32(b[loc:]) == 0x07064b50 {
		if at := le.Uint64(b[loc+8:]); at <= uint64(len(b)) && uint64(len(b))-at >= 56 && le.Uint32(b[at:]) == 0x06064b50 {
			size, offset, dirEnd = le.Uint64(b[at+40:]), le.Uint64(b[at+48:]), at
		}
	}
	count := func(at uint64) int {
		n := 0
		for n <= most && at <= uint64(len(b)) && uint64(len(b))-at >= headLen && le.Uint32(b[at:]) == 0x02014b50 {
			n++
			at += headLen + uint64(le.Uint16(b[at+28:])) + uint64(le.Uint16(b[at+30:])) + uint64(le.Uint16(b[at+32:]))
		}
		return n
	}
	n := count(offset)
	if size <= dirEnd {
		n = max(n, count(dirEnd-size))
	}
	return n
}

func unpackZip(b []byte, caps unpackCaps) ([]entry, error) {
	// zip.NewReader builds a struct for every record, directories included,
	// before anything can be counted. Directories are not entries, so there may
	// be more records than entries, but not without end.
	if caps.entries > 0 && caps.entries < math.MaxInt/4 {
		if most := 2*caps.entries + 1024; zipRecords(b, most) > most {
			return nil, &capError{fmt.Sprintf("archive holds more than %d entries and directories (maxEntries %d)", most, caps.entries)}
		}
	}
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, err
	}
	// Reject on the declared sizes up front (cheap - no decompression).
	// The declared values can lie, so the readCapped budget below stays
	// the authoritative check.
	var declared uint64
	fileCount := 0
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		fileCount++
		if caps.entries > 0 && fileCount > caps.entries {
			return nil, &capError{fmt.Sprintf("archive holds more than %d entries", caps.entries)}
		}
		if caps.entryBytes > 0 && f.UncompressedSize64 > uint64(caps.entryBytes) {
			return nil, &capError{fmt.Sprintf("an archive entry exceeds the %d-byte per-entry limit", caps.entryBytes)}
		}
		// Compare each declared size against the *remaining* total budget instead of
		// summing into `declared` and testing after: a crafted set of sizes that
		// sums past 2^64 would wrap the running total to a small value and slip
		// through the post-sum check. `declared <= total` is an invariant here, so
		// `total - declared` never underflows. A zero total means unlimited.
		if caps.total > 0 {
			maxDec := uint64(caps.total)
			if f.UncompressedSize64 > maxDec-declared {
				return nil, &capError{fmt.Sprintf("total decompressed size exceeds the %d-byte limit", caps.total)}
			}
			declared += f.UncompressedSize64
		}
	}
	var entries []entry
	budget := caps.totalBudget()
	seen := map[string]bool{}
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		if err := checkEntryName(f.Name); err != nil {
			return nil, err
		}
		// One member per name, as in a tar (unpackTar).
		if seen[memberKey(f.Name)] {
			return nil, fmt.Errorf("archive entry %q appears more than once", f.Name)
		}
		seen[memberKey(f.Name)] = true
		if kind := zipSpecialKind(f.Mode()); kind != "" {
			if caps.skipSpecial {
				continue
			}
			return nil, specialError(f.Name, kind)
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		// The declared size sizes the buffer only as far as the member's
		// compressed bytes could expand: a forged header must not make a
		// tiny archive allocate up to the cap before the read fails.
		size := int64(-1)
		if f.UncompressedSize64 <= uint64(limits.MaxAllocBytes) {
			ratio := int64(maxDeflateRatio)
			if f.Method == zip.Store {
				ratio = 1
			}
			stored := int64(len(b))
			if f.CompressedSize64 < uint64(stored) {
				stored = int64(f.CompressedSize64)
			}
			size = min(int64(f.UncompressedSize64), expansionCeiling(stored, ratio))
		}
		data, err := readCapped(rc, &budget, caps, size)
		rc.Close()
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry{
			name:   f.Name,
			data:   data,
			mode:   int64(f.Mode().Perm()),
			mtime:  zipMtime(f),
			stored: f.Method == zip.Store,
		})
	}
	return entries, nil
}

// zipSpecialKind names a zip member mode that maps to no Entry, or "" for a
// regular file. A zip symlink stores its target as the member's content, so
// without this check it would come back as a regular file holding the target
// path, unlike the same archive in tar form.
func zipSpecialKind(m fs.FileMode) string {
	switch {
	case m&fs.ModeSymlink != 0:
		return "symbolic link"
	case m&fs.ModeNamedPipe != 0:
		return "FIFO"
	case m&fs.ModeSocket != 0:
		return "socket"
	case m&fs.ModeCharDevice != 0:
		return "character device"
	case m&fs.ModeDevice != 0:
		return "block device"
	case m&fs.ModeIrregular != 0:
		return "member of unknown type"
	}
	return ""
}

// gzipBytes wraps compress/gzip for packing the tar.gz combo.
func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(b); err != nil {
		w.Close()
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// maxDeflateRatio bounds how far DEFLATE can expand its input (about 1032:1).
const maxDeflateRatio = 1032

// expansionCeiling is the most bytes n input bytes can expand to at ratio,
// saturating instead of overflowing.
func expansionCeiling(n, ratio int64) int64 {
	if c, ok := limits.MulInt64(n, ratio); ok {
		return c
	}
	return math.MaxInt64
}

// cappedReader bounds the decompressed tar.gz stream - headers and padding
// included - to the total cap (0 = unlimited): the tar members inside are
// budgeted again by unpackTar, and either cap tripping is a bomb.
type cappedReader struct {
	r     io.Reader
	left  int64
	total int64
}

func (c *cappedReader) Read(p []byte) (int, error) {
	if c.total <= 0 {
		return c.r.Read(p)
	}
	if c.left <= 0 {
		// Probe one byte: only data past the cap is a breach, not EOF at it.
		var one [1]byte
		if n, err := c.r.Read(one[:]); n == 0 {
			return 0, err
		}
		return 0, &capError{fmt.Sprintf("total decompressed size exceeds the %d-byte limit", c.total)}
	}
	if int64(len(p)) > c.left {
		p = p[:c.left]
	}
	n, err := c.r.Read(p)
	c.left -= int64(n)
	return n, err
}

// memberKey is the lookup form of a tar member name for hardlink resolution:
// slash-normalized and cleaned, so `./a/b` and `a/b` name the same member.
func memberKey(name string) string {
	return path.Clean(strings.ReplaceAll(name, "\\", "/"))
}
