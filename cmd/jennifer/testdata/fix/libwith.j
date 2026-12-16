# The builtin xWith names 0.31.0 deprecates (M32.13): each becomes x with the
# options struct as its optional last argument. The x calls that already pass
# the options, at the count a removed shape had, stay as they are.
use archive;
use asn1;
use cbor;
use compress;
use decimal as dec;
use fs;
use heap;
use httpd;
use images;
use json;
use ml;
use msgpack;
use net;
use os;
use protobuf;
use spi;
use sql;
use toml;
use xml;
use yaml;

func decoders(b as bytes, s as string) {
    def a as asn1.Value init asn1.decodeWith($b, asn1.DecodeOptions{maxDepth: 8});
    def c as cbor.Value init cbor.decodeWith($b, cbor.DecodeOptions{});
    def m as msgpack.Value init msgpack.decodeWith($b, msgpack.DecodeOptions{});
    def p as list of protobuf.Field init protobuf.decodeWith($b, protobuf.DecodeOptions{});
    def j as json.Value init json.decodeWith($s, json.DecodeOptions{});
    def e as string init json.encodeWith(1, json.EncodeOptions{indent: 2});
    def t as toml.Value init toml.decodeWith($s, toml.DecodeOptions{});
    def x as xml.Value init xml.decodeWith($s, xml.DecodeOptions{});
    def r as xml.Reader init xml.readerWith($s, xml.DecodeOptions{});
    def y as yaml.Value init yaml.decodeWith($s, yaml.DecodeOptions{});
    def u as list of archive.Entry init archive.unpackWith("tar", $b, archive.UnpackOptions{});
}

func media(img as images.Image, b as bytes) {
    def d as images.Image init images.decodeWith($b, images.DecodeOptions{maxPixels: 100});
    def e as bytes init images.encodeWith("jpeg", $img, images.EncodeOptions{quality: 80});
    def r as images.Image init images.resizeWith($img, 2, 2, images.ResizeOptions{filter: "nearest"});
    def f as images.Image init images.fitWith($img, 2, 2, images.ResizeOptions{});
    def p as bytes init compress.packWith("gzip", $b, compress.PackOptions{level: "best"});
    def u as bytes init compress.unpackWith("gzip", $b, compress.UnpackOptions{});
    def s as compress.Stream init compress.streamWith("gzip", compress.PackOptions{});
    # Already the options form: left alone.
    def r2 as images.Image init images.resize($img, 2, 2, images.ResizeOptions{filter: "nearest"});
    def p2 as bytes init compress.pack("gzip", $b, compress.PackOptions{level: "best"});
}

func numbers() {
    def r as dec.Decimal init dec.roundWith("1.25", 1, dec.RoundOptions{mode: "up"});
    def d as dec.Decimal init dec.divRoundWith(1, 3, 2, dec.RoundOptions{});
    def r2 as dec.Decimal init dec.round("1.25", 1, dec.RoundOptions{mode: "up"});
}

func models(X as list of list of any, y as list of any) {
    def a as ml.Model init ml.logisticRegressionWith($X, $y, ml.LogisticOptions{});
    def b as ml.Model init ml.kMeansWith($X, 2, ml.KMeansOptions{});
    def c as ml.Model init ml.decisionTreeWith($X, $y, ml.TreeOptions{});
    def d as ml.Model init ml.decisionTreeRegressorWith($X, $y, ml.TreeOptions{});
    def e as ml.Model init ml.randomForestWith($X, $y, ml.ForestOptions{});
    def f as ml.Model init ml.randomForestRegressorWith($X, $y, ml.ForestOptions{});
}

func system(c as net.Conn) {
    def n as net.Conn init net.connectWith("localhost:1", net.ConnectOptions{timeoutMs: 100});
    def all as bytes init net.readAllWith($c, net.ReadOptions{maxBytes: 10});
    def all2 as bytes init net.readAll($c, net.ReadOptions{maxBytes: 10});
    def ips as list of string init net.lookupWith("localhost", net.LookupOptions{});
    def names as list of string init net.reverseLookupWith("127.0.0.1", net.LookupOptions{});
    def w as fs.Watcher init fs.watchWith(".", fs.WatchOptions{intervalMs: 50});
    def h as heap.Heap init heap.newWith(func(x as int) as int { return $x; }, heap.Options{});
    def s as httpd.Server init httpd.listenWith(":0", httpd.Options{});
    def p as os.Process init os.spawnWith(["true"], os.SpawnOptions{});
    def d as spi.Device init spi.openWith("/dev/null", spi.Options{});
    def q as sql.Connection init sql.openWith("sqlite", ":memory:", sql.Options{});
}
