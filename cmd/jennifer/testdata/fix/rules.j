# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.26.0

# One call of every `jennifer fix` rule (M31.12), and the sites no rule can
# place. Not run: only rewritten and compared with rules.want.

use io;
use fs;
use net;
use math;
use channel;
use compress;
use images;
use decimal as dec;
import "csv.j";
import "dot.j";
import "ical.j";
import "imap.j";
import "jsonrpc.j";
import "mcp.j";
import "mqtt.j";
import "multipart.j";
import "oauth.j";
import "soap.j";
import "web.j";
import "webapi.j";
import "validate.j";
import "websocket.j";
import "http.j";

def const NO_CAP as int init -1;
def const CAP as int init 4096;

func read(name as string) as string {
    return $name;
}

func handler(req as soap.Request) {
    return $req.body;
}

func calls(c as net.Conn, s as imap.Session, ctx as web.Context, cfg as oauth.Config, f as fs.File) {
    def rows as list of list of string init csv.parseWith("a;b\n1;2", ";");
    def text as string init csv.formatWith($rows, ";");
    $text = csv.formatSafeWith($rows, "\t");
    def r as csv.Reader init csv.readerWith($f, ";");
    def w as csv.Writer init csv.writerWith($f, ";");
    # nested: the inner call is rewritten first, the outer on the next pass
    $text = csv.formatWith(csv.parseWith($text, ";"), ",");
    def g as dot.Graph init dot.digraph("g");
    $g = dot.nodeWith($g, "a", {"shape": "box"});
    $g = dot.edgeWith($g, "a", "b", {"label": "x"});
    def cal as ical.Calendar init ical.calendarWith("-//example//EN");
    imap.appendWith($s, "Sent", "\\Seen", $text);
    def rpc as jsonrpc.Client init jsonrpc.clientWith("https://rpc.example/api",
        {"Authorization": "Bearer t", "X-Trace": "1"});
    def m as mcp.Client init mcp.connectWith("https://mcp.example/mcp", {});
    def opts as mqtt.Options init mqtt.Options{host: "h", port: 1883};
    def will as mqtt.Will init mqtt.Will{topic: "status/#"};
    def mc as mqtt.Client init mqtt.connectWith(mqtt.Options{host: "h", port: 1883}, $will, false);
    $mc = mqtt.connectWith(mqtt.Options{}, $will, true);
    def parts as list of multipart.Part init [];
    def built as multipart.Built init multipart.buildWith($parts, "XyZ");
    def req as oauth.AuthRequest init oauth.authorizeWith($cfg, "https://app/cb", {"prompt": "consent"});
    def tok as oauth.Token init oauth.exchangeCodeWith($cfg, "code", "verifier", "https://app/cb");
    def resp as soap.Response init soap.handleWith("<x/>", "urn:a", handler, ["\{urn:auth\}Token"]);
    def fails as list of validate.Failure init [];
    webapi.failWith($ctx, 422, "invalid order", $fails);
    def ws as websocket.Conn init websocket.connectOptions("wss://x/", websocket.Options{caCert: fs.readBytes("ca.pem"), skipVerify: false});
    def wo as websocket.Options init websocket.Options{timeoutMs: 100, skipVerify: true};
    $wo.caCert = fs.readBytes("ca.pem");
    def ho as http.Options init http.Options{allowCrossOriginRedirect: true};
    $ho.allowCrossOriginRedirect = false;
    def ch as channel of int init channel.make(4);
    def n as int init channel.len($ch);
    def b as bytes init net.readAll($c, 100);
    $b = net.readAll($c, NO_CAP);
    $b = net.readAll($c, CAP);
    $b = net.readAll($c);
    $b = compress.pack("gzip", $b, "best");
    # A literal "" meant the default level: dropped, not written out.
    $b = compress.pack("gzip", $b, "");
    def st as compress.Stream init compress.stream("gzip", "fast");
    def img as images.Image init images.create(4, 4);
    $b = images.encode("jpeg", $img, 85);
    $img = images.resize($img, 2, 2, "nearest");
    $img = images.fit($img, 2, 2, "bilinear");
    def d as dec.Decimal init dec.div(1, 3, 2);
    $d = dec.div(1, 3, 2, "up");
    $d = dec.round($d, 1, "down");
    $d = dec.div(1, 4);
}

func unplaceable(c as net.Conn, s as imap.Session, h as map of string to string, opts as mqtt.Options, will as mqtt.Will, cap as int, fl as list of string) {
    imap.appendWith($s, "Sent", read("flags"), read("msg"));
    def rpc as jsonrpc.Client init jsonrpc.clientWith("https://rpc.example/api", $h);
    $rpc = jsonrpc.clientWith("https://rpc.example/api", {"A": "1", "a": "2"});
    def mc as mqtt.Client init mqtt.connectWith($opts, $will, true);
    $mc = mqtt.connectWith(mqtt.Options{host: "h", resumeSession: true}, $will, true);
    def b as bytes init net.readAll($c, $cap);
    def g as dot.Graph init dot.nodeWith(dot.digraph("g"), "a");
    io.printf("%s\n", "csv.parseWith($t, \";\") in a string stays");
    io.printf("%v\n", 'dot.nodeWith($g, "a", {}) in a raw string stays');
    io.printf("%v\n", "interpolated: {csv.parseWith("a;b", ";")}");
    imap.appendWith($s, "Sent", $fl, read("msg"));
    def wx as websocket.Options init websocket.Options{caCert: fs.readBytes("ca.pem"), timeoutMs: $cap, skipVerify: read("v") == "1"};
}
