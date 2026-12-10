# From the academy talk csv-sheets, code/stream.j (CC-BY-4.0, mplx): a real caller of a
# 0.29.0 deprecation, the corpus of `jennifer fix` (M31.12).
use io;
use fs;
import "csv.j" as csv;

def r as csv.Reader init
    csv.readerWith(fs.open("bad.csv", "read"), ";");
while (not csv.readerEof($r)) {
    try { io.printf("ok:   %s\n", csv.readRow($r)[0]); }
    catch (e) { io.printf("skip: %s (%s)\n", $e.message, $e.kind); }
}
csv.closeReader($r);
