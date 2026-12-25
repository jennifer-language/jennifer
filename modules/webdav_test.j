# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
#
# webdav_test.j - white-box tests for webdav.j. Run with:
#
#     jennifer test modules/webdav_test.j
#
# The overlay splices webdav.j in first, so it reaches the private helpers by
# bare identifier. The protocol layer is tested on its own (paths, Clark names,
# the multistatus codec against Nextcloud- and Apache-style replies); the client
# runs against an `httpd` server on a loopback port that answers canned replies
# in order and hands back what it received.
use encoding;
use httpd;
use task;
use testing;
use net;

# A canned reply.
def struct Reply {
    status as int,
    headers as map of string to string,
    body as string
};

# One request as the fake server saw it.
def struct Seen {
    method as string,
    path as string,
    headers as map of string to string,
    body as string
};

# A running fake server.
def struct Fake {
    srv as httpd.Server,
    url as string,
    t as task of list of Seen
};

# The request headers the tests look at.
def const WATCHED as list of string init [
    "Authorization",
    "Depth",
    "Destination",
    "Overwrite",
    "If-Match",
    "If-None-Match",
    "Content-Type",
    "X-Extra"
];

func serve(srv as httpd.Server, replies as list of Reply) {
    def seen as list of Seen init [];
    for (def r in $replies) {
        def req as httpd.Request init httpd.accept($srv);
        def headers as map of string to string init {};
        for (def name in WATCHED) {
            def value as string init httpd.header($req, $name);
            if ($value != "") {
                $headers[$name] = $value;
            }
        }
        $seen[] = Seen{
            method: httpd.method($req),
            path: httpd.path($req),
            headers: $headers,
            body: encoding.decode("utf-8", httpd.body($req))
        };
        for (def name in maps.keys($r.headers)) {
            httpd.setHeader($req, $name, $r.headers[$name]);
        }
        httpd.respond($req, $r.status, $r.body);
    }
    return $seen;
}

func fake(replies as list of Reply) {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def t as task of list of Seen init spawn {
        return serve($srv, $replies);
    };
    return Fake{srv: $srv, url: "http://" + httpd.address($srv), t: $t};
}

func finish(f as Fake) {
    def seen as list of Seen init task.wait($f.t);
    httpd.shutdown($f.srv);
    return $seen;
}

func reply(status as int, body as string) {
    return Reply{status: $status, headers: {}, body: $body};
}

func missed() {
    throw Error{kind: "test", message: "the call did not fail"};
}

func messageOf(e as WebdavError) {
    testing.assertEqual($e.kind, ERROR_KIND);
    return $e.message;
}

# A resource for the encoder.
func res(href as string, isDir as bool, size as int) {
    def r as Resource init emptyResource($href);
    $r.isDir = $isDir;
    $r.size = $size;
    $r.modified = 1793797509;
    $r.etag = "\"e-" + convert.toString($size) + "\"";
    return $r;
}

# What Nextcloud answers a Depth 1 PROPFIND: `d:` prefix, the oc namespace, a
# 404 propstat for what a file lacks.
def const NEXTCLOUD as string init '<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:" xmlns:s="http://sabredav.org/ns" xmlns:oc="http://owncloud.org/ns">
 <d:response>
  <d:href>/remote.php/dav/files/alice/My%20Docs/</d:href>
  <d:propstat>
   <d:prop>
    <d:getlastmodified>Wed, 04 Nov 2026 13:05:09 GMT</d:getlastmodified>
    <d:resourcetype><d:collection/></d:resourcetype>
    <d:quota-used-bytes>1024</d:quota-used-bytes>
    <d:quota-available-bytes>-3</d:quota-available-bytes>
    <d:getetag>"6909"</d:getetag>
   </d:prop>
   <d:status>HTTP/1.1 200 OK</d:status>
  </d:propstat>
  <d:propstat>
   <d:prop><d:getcontentlength/><d:getcontenttype/></d:prop>
   <d:status>HTTP/1.1 404 Not Found</d:status>
  </d:propstat>
 </d:response>
 <d:response>
  <d:href>/remote.php/dav/files/alice/My%20Docs/r%C3%A9sum%C3%A9.pdf</d:href>
  <d:propstat>
   <d:prop>
    <d:getlastmodified>Tue, 03 Nov 2026 08:00:00 GMT</d:getlastmodified>
    <d:getcontentlength>20480</d:getcontentlength>
    <d:resourcetype/>
    <d:getetag>"abc123"</d:getetag>
    <d:getcontenttype>application/pdf</d:getcontenttype>
    <oc:fileid>42</oc:fileid>
    <oc:checksums><oc:checksum>SHA1:da39</oc:checksum></oc:checksums>
   </d:prop>
   <d:status>HTTP/1.1 200 OK</d:status>
  </d:propstat>
 </d:response>
</d:multistatus>';

# What Apache mod_dav answers: the DAV: namespace as the default, its own
# prefixes for the rest, absolute URLs as hrefs, and a member that is gone.
def const APACHE as string init '<?xml version="1.0" encoding="utf-8"?>
<multistatus xmlns="DAV:" xmlns:ns0="DAV:">
<response xmlns:lp1="DAV:" xmlns:lp2="http://apache.org/dav/props/">
<href>http://dav.example.com/share/a%20b.txt</href>
<propstat>
<prop>
<lp1:resourcetype/>
<lp1:getcontentlength>5</lp1:getcontentlength>
<lp1:getlastmodified>Wed, 04 Nov 2026 13:05:09 GMT</lp1:getlastmodified>
<lp2:executable>F</lp2:executable>
</prop>
<status>HTTP/1.1 200 OK</status>
</propstat>
</response>
<response><href>/share/gone.txt</href><status>HTTP/1.1 404 Not Found</status></response>
</multistatus>';

func testPaths() {
    testing.assertEqual(cleanPath(""), "/");
    testing.assertEqual(cleanPath("/"), "/");
    testing.assertEqual(cleanPath("/a/b/"), "/a/b");
    for (def bad in ["a", "/a/../b", "/a//b", "/./a", "/a\nb"]) {
        try {
            cleanPath($bad);
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "a path");
        }
    }
    testing.assertEqual(encodeHref("/My Docs/a+b.txt", false), "/My%20Docs/a%2Bb.txt");
    testing.assertEqual(encodeHref("/My Docs", true), "/My%20Docs/");
    testing.assertEqual(encodeHref("/", true), "/");
    testing.assertEqual(decodeHref("/My%20Docs/"), "/My Docs/");
    testing.assertEqual(decodeHref("https://host:8443/a%2Fb"), "/a/b");
    testing.assertEqual(decodeHref("http://host"), "/");
}

func testClarkNames() {
    testing.assertEqual(clark(DAV_NS, "getetag"), "\{DAV:\}getetag");
    testing.assertEqual(
        clarkParts("\{http://owncloud.org/ns\}fileid"),
        ["http://owncloud.org/ns", "fileid"]);
    try {
        clarkParts("getetag");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "a property name is \{namespace\}local");
    }
}

func testParseNextcloud() {
    def got as list of Resource init parseMultistatus(NEXTCLOUD);
    testing.assertEqual(len($got), 2);
    testing.assertEqual($got[0].href, "/remote.php/dav/files/alice/My Docs/");
    testing.assertEqual($got[0].name, "My Docs");
    testing.assertTrue($got[0].isDir);
    testing.assertEqual($got[0].modified, 1793797509);
    testing.assertEqual($got[0].quotaUsed, 1024);
    testing.assertEqual($got[0].quotaAvailable, -3);
    testing.assertEqual($got[0].etag, "\"6909\"");
    testing.assertEqual($got[1].name, "résumé.pdf");
    testing.assertFalse($got[1].isDir);
    testing.assertEqual($got[1].size, 20480);
    testing.assertEqual($got[1].contentType, "application/pdf");
    testing.assertEqual($got[1].quotaUsed, -1);
    testing.assertEqual($got[1].props["\{http://owncloud.org/ns\}fileid"], "42");
    testing.assertContains($got[1].props["\{http://owncloud.org/ns\}checksums"], "SHA1:da39");
}

func testParseApache() {
    def got as list of Resource init parseMultistatus(APACHE);
    testing.assertEqual(len($got), 1);
    testing.assertEqual($got[0].href, "/share/a b.txt");
    testing.assertEqual($got[0].size, 5);
    testing.assertEqual($got[0].props["\{http://apache.org/dav/props/\}executable"], "F");
    for (def bad in ["not xml", "<other xmlns=\"DAV:\"/>", "<multistatus/>"]) {
        try {
            parseMultistatus($bad);
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "the reply is not");
        }
    }
}

func testMultistatusRoundTrip() {
    def dir as Resource init res("/files/My Docs/", true, 0);
    $dir.quotaUsed = 10;
    $dir.quotaAvailable = 90;
    def file as Resource init res("/files/My Docs/a&b.txt", false, 5);
    $file.contentType = "text/plain";
    $file.props["\{http://owncloud.org/ns\}fileid"] = "7";
    def text as string init multistatus([$dir, $file]);
    testing.assertContains($text, "<d:href>/files/My%20Docs/</d:href>");
    testing.assertContains($text, "a%26b.txt");
    def back as list of Resource init parseMultistatus($text);
    testing.assertEqual(len($back), 2);
    testing.assertEqual($back[0], $dir);
    testing.assertEqual($back[1], $file);
}

func testRequestBodies() {
    def body as string init propfindBody(["\{DAV:\}getetag", "\{http://owncloud.org/ns\}fileid"]);
    def doc as xml.Value init xml.decode($body);
    def ns as map of string to string init {"d": DAV_NS, "oc": "http://owncloud.org/ns"};
    testing.assertTrue(xml.has($doc, "d:prop/d:getetag", $ns));
    testing.assertTrue(xml.has($doc, "d:prop/oc:fileid", $ns));
    testing.assertTrue(xml.has(xml.decode(propfindBody([])), "d:allprop", $ns));
    def patch as xml.Value init xml.decode(proppatchBody(
        {
            "\{http://owncloud.org/ns\}favorite": "1"
        },
        ["\{DAV:\}displayname"]));
    testing.assertEqual(xml.text(xml.get($patch, "d:set/d:prop/oc:favorite", $ns)), "1");
    testing.assertTrue(xml.has($patch, "d:remove/d:prop/d:displayname", $ns));
}

func testConnect() {
    def c as Client init connect("https://cloud.example.com/remote.php/dav/files/al%20ice/");
    testing.assertEqual($c.url, "https://cloud.example.com/remote.php/dav/files/al%20ice");
    testing.assertEqual($c.basePath, "/remote.php/dav/files/al ice");
    testing.assertEqual($c.timeoutMs, 30000);
    testing.assertEqual(connect("http://nas:5005").basePath, "");
    testing.assertEqual(withTimeout($c, 0).timeoutMs, 30000);
    testing.assertEqual(withToken($c, "t0k").headers["Authorization"], "Bearer t0k");
    testing.assertEqual(
        withBasicAuth($c, "alice", "pw").headers["Authorization"],
        "Basic YWxpY2U6cHc=");
    testing.assertTrue(withSkipVerify($c).tlsOptions.skipVerify);
    testing.assertFalse(
        withCA(withSkipVerify($c), encoding.encode("utf-8", "PEM")).tlsOptions.skipVerify);
    for (def bad in ["ftp://host", "https://host/a?x=1", "https://host/a#f", "host/a"]) {
        try {
            connect($bad);
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "a WebDAV URL is");
        }
    }
    try {
        withHeader($c, "X-Evil", "a\r\nInjected: 1");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "a header is");
    }
    try {
        withBasicAuth($c, "al:ice", "pw");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "holds no :");
    }
}

func testReadDirAndStat() {
    def g as Fake init fake([
        reply(
            207,
            multistatus([
                res("/dav/al ice/Docs/", true, 0),
                res("/dav/al ice/Docs/a.txt", false, 5),
                res("/dav/al ice/Docs/Sub/", true, 0)
            ])),
        reply(207, multistatus([res("/dav/al ice/Docs/a.txt", false, 5)]))
    ]);
    def c as Client init withHeader(
        withBasicAuth(connect($g.url + "/dav/al%20ice"), "alice", "pw"),
        "X-Extra",
        "1");
    def entries as list of Resource init readDir($c, "/Docs");
    def one as Resource init stat($c, "/Docs/a.txt");
    def seen as list of Seen init finish($g);
    testing.assertEqual(len($entries), 2);
    testing.assertEqual($entries[0].path, "/Docs/a.txt");
    testing.assertEqual($entries[1].path, "/Docs/Sub");
    testing.assertTrue($entries[1].isDir);
    testing.assertEqual($one.size, 5);
    testing.assertEqual($seen[0].method, "PROPFIND");
    testing.assertEqual($seen[0].path, "/dav/al ice/Docs/");
    testing.assertEqual($seen[0].headers["Depth"], "1");
    testing.assertEqual($seen[0].headers["Authorization"], "Basic YWxpY2U6cHc=");
    testing.assertEqual($seen[0].headers["X-Extra"], "1");
    testing.assertContains($seen[0].headers["Content-Type"], "application/xml");
    testing.assertContains($seen[0].body, "getetag");
    testing.assertEqual($seen[1].path, "/dav/al ice/Docs/a.txt");
    testing.assertEqual($seen[1].headers["Depth"], "0");
}

func testReadDirOfAFile() {
    def f as Fake init fake([reply(207, multistatus([res("/a.txt", false, 5)]))]);
    try {
        readDir(connect($f.url), "/a.txt");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "not a collection");
    }
    finish($f);
}

# A listed path that is not a direct member (here an entry elsewhere in the
# tree) is refused, so walk cannot wander out of the collection it was given.
func testReadDirRefusesNonMembers() {
    def f as Fake init fake([
        reply(207, multistatus([res("/Docs/", true, 0), res("/Private/key.txt", false, 3)]))
    ]);
    try {
        readDir(connect($f.url), "/Docs");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "not a member");
    }
    finish($f);
}

# A member named "." or ".." (written escaped, as a hostile server may) is
# refused too: a caller saving members by name would leave its directory.
func testReadDirRefusesDotMembers() {
    for (def name in ["..", "%2e%2e", "."]) {
        def body as string init '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">' +
            '<d:response><d:href>/Docs/</d:href><d:propstat><d:prop><d:resourcetype>' +
            '<d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status>' +
            '</d:propstat></d:response><d:response><d:href>/Docs/' + $name + '</d:href>' +
            '<d:propstat><d:prop><d:getcontentlength>3</d:getcontentlength></d:prop>' +
            '<d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>';
        def f as Fake init fake([reply(207, $body)]);
        try {
            readDir(connect($f.url), "/Docs");
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "not a member");
        }
        finish($f);
    }
}

# davBody is a multistatus of a collection `/dav/` and one member `href`.
func davBody(href as string) {
    return '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:">' +
        '<d:response><d:href>/dav/</d:href><d:propstat><d:prop><d:resourcetype>' +
        '<d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status>' +
        '</d:propstat></d:response><d:response><d:href>' + $href + '</d:href>' +
        '<d:propstat><d:prop><d:getcontentlength>3</d:getcontentlength></d:prop>' +
        '<d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>';
}

# For "/", every href is below the collection by prefix, so a path outside the
# client's base path or a URL on another server must be refused on its own.
func testReadDirOfRootRefusesForeignHrefs() {
    def cases as map of string to string init {
        "/etc": "outside",
        "http://evil.example/dav/secret": "another server",
        "https://127.0.0.1/dav/x": "another server",
        "ftp://h/dav/x": "http(s)://host/path"
    };
    for (def href in $cases) {
        def f as Fake init fake([reply(207, davBody($href))]);
        try {
            readDir(connect($f.url + "/dav"), "/");
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), $cases[$href]);
        }
        finish($f);
    }
    # The client's own origin, its scheme and host in capitals and the default
    # port spelled out or not, is fine.
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def url as string init "http://" + httpd.address($srv);
    def own as string init "HTTP://" + httpd.address($srv) + "/dav/a.txt";
    def t as task of list of Seen init spawn {
        return serve($srv, [reply(207, davBody($own))]);
    };
    def got as list of Resource init readDir(connect($url + "/dav"), "/");
    finish(Fake{srv: $srv, url: $url, t: $t});
    testing.assertEqual(len($got), 1);
    testing.assertEqual($got[0].path, "/a.txt");
    testing.assertEqual(originOf("https", "H:443"), originOf("HTTPS", "h"));
}

# A server that never answers is the generic kind "timeout", passed on as it
# is, not a WebdavError.
func testATimeoutStaysATimeout() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def c as Client init withTimeout(connect("http://" + net.address($listener)), 200);
    def data as bytes init encoding.encode("utf-8", "hi");
    for (def op in ["stat", "get", "put"]) {
        try {
            if ($op == "stat") {
                stat($c, "/a.txt");
            } elseif ($op == "get") {
                get($c, "/a.txt");
            } else {
                put($c, "/a.txt", $data);
            }
            missed();
        } catch (e) {
            testing.assertEqual($e.kind, "timeout");
        }
    }
    net.close($listener);
}

func testRedirectToTheCollection() {
    # Apache answers a collection named without its slash with a redirect.
    def g as Fake init fake([
        Reply{status: 301, headers: {"Location": "/Docs/"}, body: ""},
        reply(207, multistatus([res("/Docs/", true, 0)]))
    ]);
    def r as Resource init stat(connect($g.url), "/Docs");
    def seen as list of Seen init finish($g);
    testing.assertTrue($r.isDir);
    testing.assertEqual($seen[1].path, "/Docs/");
}

func testExists() {
    def f as Fake init fake([
        reply(207, multistatus([res("/a.txt", false, 1)])),
        reply(404, ""),
        reply(500, "")
    ]);
    def c as Client init connect($f.url);
    testing.assertTrue(exists($c, "/a.txt"));
    testing.assertFalse(exists($c, "/b.txt"));
    try {
        exists($c, "/c.txt");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "PROPFIND /c.txt: HTTP 500");
    }
    finish($f);
}

# A file over get's maxBytes is the generic kind "limit", with the request in
# the message, not a WebdavError; the deprecated getWith caps the same.
func testGetOverMaxBytesIsLimit() {
    def f as Fake init fake([
        reply(200, strings.replicate("x", 4096)),
        reply(200, strings.replicate("x", 4096))
    ]);
    try {
        get(connect($f.url), "/big.bin", GetOptions{maxBytes: 1024});
        missed();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
        testing.assertContains($e.message, "webdav: GET /big.bin: ");
    }
    try {
        getWith(connect($f.url), "/big.bin", GetOptions{maxBytes: 1024});
        missed();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    finish($f);
}

# A negative maxBytes is refused before any request, not taken as no limit.
func testGetNegativeMaxBytesThrows() {
    def f as Fake init fake([]);
    try {
        get(connect($f.url), "/a.txt", GetOptions{maxBytes: -1});
        missed();
    } catch (e) {
        def we as WebdavError init $e;
        testing.assertEqual($we.kind, "webdav");
        testing.assertContains($we.message, "maxBytes must be >= 0");
    }
    testing.assertEqual(len(finish($f)), 0);
}

# A refused connection is http's net.NetError (kind "net"), passed on as it
# is on every request path, not a WebdavError.
func testARefusedConnectionIsANetError() {
    def listener as net.Listener init net.listen("127.0.0.1:0");
    def c as Client init connect("http://" + net.address($listener));
    net.close($listener);
    def data as bytes init encoding.encode("utf-8", "hi");
    for (def op in ["stat", "get", "put"]) {
        try {
            if ($op == "stat") {
                stat($c, "/a.txt");
            } elseif ($op == "get") {
                get($c, "/a.txt");
            } else {
                put($c, "/a.txt", $data);
            }
            missed();
        } catch (e) {
            testing.assertEqual($e.kind, "net");
            testing.assertEqual($e.reason, "refused");
        }
    }
}

# A reply past xml's nesting cap is kind "limit", not a WebdavError.
func testADecodingCapIsALimit() {
    def deep as string init strings.replicate("<a>", 1001);
    try {
        parseMultistatus($deep);
        missed();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    def f as Fake init fake([reply(207, $deep)]);
    try {
        readDir(connect($f.url), "/");
        missed();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
    finish($f);
}

# firstFailed reads a failed member off a 207 reply; a malformed one names
# none, but a reply past xml's nesting cap stays kind "limit".
func testFirstFailedPassesALimitOn() {
    def bad as Failed init firstFailed("not xml <");
    testing.assertEqual($bad.path, "");
    testing.assertEqual($bad.status, 207);
    try {
        firstFailed(strings.replicate("<a>", 1001));
        missed();
    } catch (e) {
        testing.assertEqual($e.kind, "limit");
    }
}

func putEmptyType() {
    def o as PutOptions;
    $o.contentType = "";
    put(connect("http://127.0.0.1:9/"), "/a.txt", encoding.encode("utf-8", "x"), $o);
}
# PutOptions declares its media type; an explicit "" is refused before
# anything is sent.
func testPutOptionsDefault() {
    def o as PutOptions;
    testing.assertEqual($o.contentType, "application/octet-stream");
    testing.assertThrows("putEmptyType", "webdav");
}

func testGetAndPut() {
    def f as Fake init fake([
        reply(200, "hello"),
        Reply{status: 201, headers: {"ETag": "\"v1\""}, body: ""},
        reply(412, ""),
        reply(204, ""),
        reply(404, "")
    ]);
    def c as Client init connect($f.url);
    testing.assertEqual(encoding.decode("utf-8", get($c, "/a b.txt")), "hello");
    def data as bytes init encoding.encode("utf-8", "hi");
    testing.assertEqual(put($c, "/a.txt", $data), "\"v1\"");
    try {
        put(
            $c,
            "/a.txt",
            $data,
            PutOptions{contentType: "text/plain", ifMatch: "\"v0\"", onlyIfNew: false});
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "PUT /a.txt: HTTP 412");
    }
    # the deprecated putWith still sends its options
    testing.assertEqual(
        putWith(
            $c,
            "/n.txt",
            $data,
            PutOptions{contentType: "application/octet-stream", ifMatch: "", onlyIfNew: true}),
        "");
    # A weak tag can never match If-Match: refused before anything is sent.
    try {
        put(
            $c,
            "/a.txt",
            $data,
            PutOptions{
                contentType: "application/octet-stream",
                ifMatch: 'W/"5-6"',
                onlyIfNew: false
            });
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "ifMatch needs a strong ETag");
    }
    try {
        get($c, "/missing");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "GET /missing: HTTP 404");
    }
    def seen as list of Seen init finish($f);
    testing.assertEqual($seen[0].path, "/a b.txt");
    testing.assertEqual($seen[1].method, "PUT");
    testing.assertEqual($seen[1].body, "hi");
    testing.assertEqual($seen[1].headers["Content-Type"], "application/octet-stream");
    testing.assertEqual($seen[2].headers["If-Match"], "\"v0\"");
    testing.assertEqual($seen[2].headers["Content-Type"], "text/plain");
    testing.assertEqual($seen[3].headers["If-None-Match"], "*");
    try {
        put($c, "/", $data);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "the root is a collection");
    }
}

func testMkdir() {
    def f as Fake init fake([
        reply(201, ""),
        reply(405, ""),
        reply(207, multistatus([res("/Backups/", true, 0)])),
        reply(201, ""),
        reply(201, ""),
        reply(405, ""),
        reply(207, multistatus([res("/x", false, 3)]))
    ]);
    def c as Client init connect($f.url);
    mkdir($c, "/New");
    mkdirAll($c, "/Backups/2026/11");
    try {
        mkdirAll($c, "/x/y");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "MKCOL /x: a file is in the way");
    }
    def seen as list of Seen init finish($f);
    testing.assertEqual($seen[0].method, "MKCOL");
    testing.assertEqual($seen[1].path, "/Backups");
    testing.assertEqual($seen[2].method, "PROPFIND");
    testing.assertEqual($seen[3].path, "/Backups/2026");
    testing.assertEqual($seen[4].path, "/Backups/2026/11");
}

func testDeleteMoveCopy() {
    def partial as string init '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response>' +
        '<d:href>/Old/locked.txt</d:href><d:status>HTTP/1.1 423 Locked</d:status></d:response>' +
        '</d:multistatus>';
    def f as Fake init fake([
        reply(204, ""),
        reply(207, $partial),
        reply(201, ""),
        reply(204, ""),
        reply(412, "")
    ]);
    def c as Client init connect($f.url + "/dav");
    delete($c, "/a.txt");
    try {
        delete($c, "/Old");
        missed();
    } catch (e) {
        testing.assertContains(
            messageOf($e),
            "kept part of it, e.g. \"/Old/locked.txt\" (HTTP 423)");
        # a WebdavError: the request, and the failed member with its status
        testing.assertEqual($e.method, "DELETE");
        testing.assertEqual($e.path, "/Old");
        testing.assertEqual($e.status, 423);
        testing.assertEqual($e.member, "/Old/locked.txt");
    }
    move($c, "/Inbox/scan.pdf", "/Docs/scan 1.pdf", false);
    copy($c, "/Templates", "/Docs/Templates", true);
    try {
        move($c, "/a", "/b", false);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "MOVE /a: HTTP 412");
        testing.assertEqual($e.method, "MOVE");
        testing.assertEqual($e.status, 412);
        testing.assertEqual($e.member, "");
    }
    def seen as list of Seen init finish($f);
    testing.assertEqual($seen[0].method, "DELETE");
    testing.assertEqual($seen[2].method, "MOVE");
    testing.assertEqual($seen[2].headers["Destination"], $f.url + "/dav/Docs/scan%201.pdf");
    testing.assertEqual($seen[2].headers["Overwrite"], "F");
    testing.assertEqual($seen[3].method, "COPY");
    testing.assertEqual($seen[3].headers["Overwrite"], "T");
    testing.assertEqual($seen[3].headers["Depth"], "infinity");
    for (def bad in ["/", ""]) {
        try {
            delete($c, $bad);
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "refusing to delete");
        }
    }
}

func testPropfindAndProppatch() {
    def refused as string init '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:" ' +
        'xmlns:oc="http://owncloud.org/ns"><d:response><d:href>/a.txt</d:href><d:propstat>' +
        '<d:prop><oc:fileid/></d:prop><d:status>HTTP/1.1 403 Forbidden</d:status>' +
        '</d:propstat></d:response></d:multistatus>';
    def withId as Resource init res("/a.txt", false, 1);
    $withId.props["\{http://owncloud.org/ns\}fileid"] = "42";
    def f as Fake init fake([
        reply(207, multistatus([$withId])),
        reply(207, multistatus([$withId])),
        reply(207, $refused)
    ]);
    def c as Client init connect($f.url);
    def got as list of Resource init propfind(
        $c,
        "/a.txt",
        0,
        ["\{http://owncloud.org/ns\}fileid"]);
    testing.assertEqual($got[0].props["\{http://owncloud.org/ns\}fileid"], "42");
    proppatch($c, "/a.txt", {"\{http://owncloud.org/ns\}favorite": "1"}, []);
    try {
        proppatch($c, "/a.txt", {"\{http://owncloud.org/ns\}fileid": "9"}, []);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "HTTP 403 for \{http://owncloud.org/ns\}fileid");
    }
    def seen as list of Seen init finish($f);
    testing.assertEqual($seen[1].method, "PROPPATCH");
    testing.assertContains($seen[1].body, "favorite");
    try {
        propfind($c, "/", 2, []);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "a depth is 0 or 1");
    }
}

func testWalk() {
    def f as Fake init fake([
        reply(
            207,
            multistatus([res("/", true, 0), res("/a.txt", false, 1), res("/Sub/", true, 0)])),
        reply(207, multistatus([res("/Sub/", true, 0), res("/Sub/b.txt", false, 2)]))
    ]);
    def all as list of Resource init walk(connect($f.url), "/");
    def seen as list of Seen init finish($f);
    testing.assertEqual(len($all), 3);
    testing.assertEqual($all[2].path, "/Sub/b.txt");
    testing.assertEqual($seen[1].path, "/Sub/");
}

func testMessagesStayOneLine() {
    def f as Fake init fake([Reply{status: 500, headers: {}, body: ""}]);
    try {
        stat(connect($f.url), "/a.txt");
        missed();
    } catch (e) {
        testing.assertFalse(strings.contains(messageOf($e), convert.fromCodepoint(10)));
    }
    finish($f);
    def long as string init "/" + strings.replicate("x", 200) + convert.fromCodepoint(27) + "[31m";
    try {
        cleanPath($long[1..]);
        missed();
    } catch (e) {
        testing.assertFalse(strings.contains(messageOf($e), convert.fromCodepoint(27)));
        testing.assertContains(messageOf($e), "...");
    }
}

func testNoExternalEntities() {
    def body as string init '<?xml version="1.0"?><!DOCTYPE d:multistatus [<!ENTITY e SYSTEM ' +
        '"file:///etc/hostname">]><d:multistatus xmlns:d="DAV:"><d:response><d:href>/&e;' +
        '</d:href></d:response></d:multistatus>';
    try {
        parseMultistatus($body);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "the reply is not XML");
    }
}

func testValidationFixes() {
    # A base path matches whole segments only.
    def c as Client init connect("https://h/dav");
    testing.assertEqual(relative($c, "/dav"), "/");
    testing.assertEqual(relative($c, "/dav/x"), "/x");
    try {
        relative($c, "/davfoo/x");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "outside");
    }
    # A bad escape from a server is a webdav error, not a uri one.
    try {
        decodeHref("/a%zzb");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "a bad % escape");
    }
    # Credentials in the URL would travel in every Destination header.
    try {
        connect("https://user:pw@host/dav");
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "without credentials");
    }
    for (def name in ["Content-Length", "transfer-encoding", "Host", "Connection"]) {
        try {
            withHeader($c, $name, "0");
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "the client sets");
        }
    }
    testing.assertEqual(statusCode("HTTP/1.1 423 Locked"), 423);
    testing.assertEqual(statusCode(" HTTP/1.1 200 "), 200);
    for (def line in [
        "HTTP/1.1",
        "HTTP/1.1 abc",
        "HTTP/1.1 2000 OK",
        "200 OK",
        "HTTP/1.1 099 X",
        ""
    ]) {
        try {
            statusCode($line);
            missed();
        } catch (e) {
            testing.assertContains(messageOf($e), "a DAV:status is");
        }
    }
    testing.assertTrue(sameTarget("/Docs/", "http://h/Docs/"));
    testing.assertFalse(sameTarget("%zz", "http://h/Docs/"));
    testing.assertFalse(sameTarget("", "http://h/Docs/"));
}

# One multistatus response holding `inner` (propstats or a status).
func oneResponse(inner as string) {
    return '<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response>' + $inner +
        '</d:response></d:multistatus>';
}

# A 200 propstat holding `props`.
func okProps(props as string) {
    return '<d:href>/a.txt</d:href><d:propstat><d:prop>' + $props +
        '</d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>';
}

func testMalformedMultistatusIsAnError() {
    def bad as map of string to string init {
        "no href": '<d:propstat><d:prop><d:getetag>"1"</d:getetag></d:prop>' +
            '<d:status>HTTP/1.1 200 OK</d:status></d:propstat>',
        "no propstat or status": '<d:href>/a.txt</d:href>',
        "bad response status": '<d:href>/a.txt</d:href><d:status>gone</d:status>',
        "propstat without status": '<d:href>/a.txt</d:href><d:propstat><d:prop>' +
            '<d:getetag>"1"</d:getetag></d:prop></d:propstat>',
        "bad propstat status": '<d:href>/a.txt</d:href><d:propstat><d:prop>' +
            '<d:getetag>"1"</d:getetag></d:prop><d:status>HTTP/1.1 OK</d:status></d:propstat>',
        "length not a number": okProps('<d:getcontentlength>12kB</d:getcontentlength>'),
        "length empty": okProps('<d:getcontentlength/>'),
        "length negative": okProps('<d:getcontentlength>-1</d:getcontentlength>'),
        "quota not a number": okProps('<d:quota-used-bytes>lots</d:quota-used-bytes>'),
        "date not RFC 1123": okProps('<d:getlastmodified>2026-11-04T13:05:09Z</d:getlastmodified>')
    };
    for (def why in lists.sort(maps.keys($bad))) {
        def kind as string init "";
        try {
            parseMultistatus(oneResponse($bad[$why]));
        } catch (e) {
            $kind = $e.kind;
        }
        testing.assertEqual($why + ": " + $kind, $why + ": webdav");
    }
    # A negative quota is how Nextcloud reports "unlimited"; it stays readable.
    def props as string init '<d:quota-available-bytes>-3</d:quota-available-bytes>' +
        '<d:getcontentlength>7</d:getcontentlength>';
    def ok as list of Resource init parseMultistatus(oneResponse(okProps($props)));
    testing.assertEqual($ok[0].quotaAvailable, -3);
    testing.assertEqual($ok[0].size, 7);
}

func testProppatchNeedsAStatus() {
    def f as Fake init fake([
        reply(
            207,
            oneResponse('<d:href>/a.txt</d:href><d:propstat><d:prop>' +
                '<x:fav xmlns:x="urn:x"/></d:prop></d:propstat>'))
    ]);
    def c as Client init connect($f.url);
    try {
        proppatch($c, "/a.txt", {clark("urn:x", "fav"): "1"}, []);
        missed();
    } catch (e) {
        testing.assertContains(messageOf($e), "a DAV:propstat has no DAV:status");
    }
    finish($f);
}

# The kind and status a call throws, or "" when it returns.
func refusal(c as Client, op as string) {
    try {
        if ($op == "readDir") {
            readDir($c, "/");
        } elseif ($op == "get") {
            get($c, "/a.txt");
        } else {
            put($c, "/a.txt", encoding.encode("utf-8", "x"));
        }
    } catch (e) {
        if ($e.kind == ERROR_KIND) {
            def w as WebdavError init $e;
            return $w.kind + " " + convert.toString($w.status);
        }
        return $e.kind;
    }
    return "";
}

func testACredentialNeedsHttps() {
    # dav.invalid never resolves: "webdav 0" proves the refusal came before a dial.
    def plain as Client init connect("http://dav.invalid/remote.php/dav");
    for (def op in ["readDir", "get", "put"]) {
        testing.assertEqual(refusal(withBasicAuth($plain, "alice", "pw"), $op), "webdav 0");
        testing.assertEqual(refusal(withToken($plain, "tok"), $op), "webdav 0");
        testing.assertEqual(refusal(withHeader($plain, "cookie", "s=1"), $op), "webdav 0");
        # No credential, or the opt-in: the request goes on to the failing dial.
        testing.assertEqual(refusal($plain, $op), "net");
        def optIn as Client init withBasicAuth($plain, "alice", "pw");
        $optIn.allowInsecureHttp = true;
        testing.assertEqual(refusal($optIn, $op), "net");
    }
    # Loopback http:// is allowed with a credential.
    def f as Fake init fake([reply(201, "")]);
    def c as Client init withBasicAuth(connect($f.url), "alice", "pw");
    testing.assertEqual(refusal($c, "put"), "");
    testing.assertEqual(finish($f)[0].headers["Authorization"], http.basic("alice", "pw"));
}

# A negative timeout is refused, not taken for the 30 s default.
func negativeTimeout() {
    withTimeout(connect("https://cloud.example.com/dav"), -1);
}

func testNegativeTimeoutThrows() {
    testing.assertThrows("negativeTimeout", "webdav");
    testing.assertEqual(withTimeout(connect("https://cloud.example.com/dav"), 5).timeoutMs, 5);
}

# --- replies that report a failure beside the status line ---

# multi is a multistatus of `inner`.
func multi(inner as string) {
    return '<d:multistatus xmlns:d="DAV:">' + $inner + '</d:multistatus>';
}

# listed is a response with a resource type; stated one with a status only.
func listed(href as string, kind as string) {
    return '<d:response><d:href>' + $href + '</d:href><d:propstat><d:prop><d:resourcetype>' +
        $kind + '</d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat>' +
        '</d:response>';
}
func stated(href as string, status as string) {
    return '<d:response><d:href>' + $href + '</d:href><d:status>HTTP/1.1 ' + $status +
        '</d:status></d:response>';
}

# failure runs `op` and returns "<status> <member>" of the WebdavError it throws,
# "" when it returns.
func failure(op as func() as null) {
    try {
        $op();
    } catch (e) {
        if ($e.kind != ERROR_KIND) {
            return $e.kind;
        }
        def w as WebdavError init $e;
        return convert.toString($w.status) + " " + $w.member;
    }
    return "";
}

# A listing with a member the server could not report, or one it cut short, is
# an error; a member that vanished is not.
func testAnIncompleteListingIsAnError() {
    def dir as string init listed("/d/", "<d:collection/>") + listed("/d/a", "");
    def noAccess as string init '<d:response><d:href>/d/b</d:href><d:propstat><d:prop>' +
        '<d:resourcetype/></d:prop><d:status>HTTP/1.1 403 Forbidden</d:status></d:propstat>' +
        '</d:response>';
    def f as Fake init fake([
        reply(207, multi($dir + stated("/d/", "507 Insufficient Storage"))),
        reply(207, multi($dir + stated("/d/b", "403 Forbidden"))),
        reply(207, multi($dir + $noAccess)),
        reply(207, multi($dir + stated("/d/b", "404 Not Found")))
    ]);
    def c as Client init connect($f.url);
    testing.assertEqual(failure(func() as null {
        readDir($c, "/d");
    }), "507 /d/");
    testing.assertEqual(failure(func() as null {
        walk($c, "/d");
    }), "403 /d/b");
    testing.assertEqual(failure(func() as null {
        readDir($c, "/d");
    }), "403 /d/b");
    testing.assertEqual(len(readDir($c, "/d")), 1);
    finish($f);
}

func testProppatchReadsEveryStatus() {
    def f as Fake init fake([
        reply(207, multi(stated("/a", "423 Locked"))),
        reply(207, "<html/>"),
        reply(207, multi("")),
        reply(207, multi("<d:response><d:href>/a</d:href></d:response>")),
        reply(207, multi(stated("/a", "200 OK")))
    ]);
    def c as Client init connect($f.url);
    def patch as func() as null init func() as null {
        proppatch($c, "/a", {clark("urn:x", "fav"): "1"}, []);
    };
    for (def want in ["423 ", "0 ", "0 ", "0 ", ""]) {
        testing.assertEqual(failure($patch), $want);
    }
    finish($f);
}

# A member the server did delete is not the one that failed.
func testTheFailedMemberIsNotASuccess() {
    def body as string init multi(stated("/d/ok", "200 OK") + stated("/d/x", "423 Locked"));
    def f as Fake init fake([reply(207, $body), reply(207, $body)]);
    def c as Client init connect($f.url);
    testing.assertEqual(failure(func() as null {
        delete($c, "/d");
    }), "423 /d/x");
    testing.assertEqual(failure(func() as null {
        move($c, "/d", "/e", true);
    }), "423 /d/x");
    finish($f);
}

# An error page in another charset does not hide the status.
func testAPageNotUtf8KeepsTheStatus() {
    def srv as httpd.Server init httpd.listen("127.0.0.1:0");
    def t as task of null init spawn {
        for (def status in [404, 201, 403, 207]) {
            def req as httpd.Request init httpd.accept($srv);
            httpd.respond($req, $status, encoding.encode("iso-8859-1", "<h1>für</h1>"));
        }
    };
    def c as Client init connect("http://" + httpd.address($srv));
    testing.assertFalse(exists($c, "/a"));
    mkdir($c, "/new");
    testing.assertEqual(failure(func() as null {
        stat($c, "/a");
    }), "403 ");
    testing.assertEqual(failure(func() as null {
        stat($c, "/a");
    }), "207 ");
    task.wait($t);
    httpd.shutdown($srv);
}

func connectTo(url as string) {
    connect($url);
}
func testConnectChecksTheWholeUrl() {
    for (def bad in [
        "https://h/%zz",
        "https://h/%ff",
        "https://h:99999/dav",
        "https://h:8x/dav",
        "https://[::1/dav"
    ]) {
        testing.assertThrowsArgs("connectTo", [$bad], "webdav");
    }
    testing.assertEqual(connect("https://[::1]:8443/a%20b/").basePath, "/a b");
}

# A header set twice in different case is sent once, the last value.
func testHeadersReplaceAnyCase() {
    def f as Fake init fake([reply(201, ""), reply(404, "")]);
    def c as Client init withHeader(connect($f.url), "authorization", "old");
    $c = withBasicAuth(withHeader($c, "content-type", "x/y"), "alice", "pw");
    $c = withHeader(withHeader($c, "x-extra", "1"), "X-Extra", "2");
    $c = withHeader($c, "depth", "9");
    testing.assertEqual(len($c.headers), 4);
    put($c, "/a.txt", encoding.encode("utf-8", "x"));
    exists($c, "/a.txt");
    def seen as list of Seen init finish($f);
    testing.assertEqual($seen[0].headers["Content-Type"], "application/octet-stream");
    testing.assertEqual($seen[0].headers["Authorization"], http.basic("alice", "pw"));
    testing.assertEqual($seen[0].headers["X-Extra"], "2");
    testing.assertEqual($seen[1].headers["Depth"], "0");
}
