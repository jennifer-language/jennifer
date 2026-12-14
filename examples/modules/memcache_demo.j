#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Cache values in memcached with the memcache module.
 * Needs a memcached server on 127.0.0.1:11211 and the default `jennifer` binary (the module uses
 * `net`). With no server running it prints the connection error rather than failing. Not a golden
 * test (it needs a live server); it demonstrates the surface.
 * @module memcache_demo
 */
use io;
import "../../modules/memcache.j" as memcache;

def opts as memcache.Options init memcache.Options{host: "127.0.0.1", port: 11211};

try {
    def mc as memcache.Session init memcache.connect($opts);

    # set / get with a TTL.
    memcache.set($mc, "greeting", "hello from jennifer", 60);
    io.printf("get      -> %s\n", memcache.get($mc, "greeting"));
    io.printf("miss     -> [%s]\n", memcache.get($mc, "absent"));

    # add stores only if absent: the second call reports false.
    io.printf("add new  -> %t\n", memcache.add($mc, "once", "1", 60));
    io.printf("add again-> %t\n", memcache.add($mc, "once", "2", 60));

    # atomic counters.
    memcache.set($mc, "hits", "0", 0);
    io.printf("incr     -> %d\n", memcache.incr($mc, "hits", 1));
    io.printf("incr     -> %d\n", memcache.incr($mc, "hits", 4));
    io.printf("decr     -> %d\n", memcache.decr($mc, "hits", 2));

    # Multi-key get in one round-trip (missing keys are simply absent).
    memcache.set($mc, "a", "1", 60);
    memcache.set($mc, "b", "2", 60);
    def many as map of string to string init memcache.getMulti($mc, ["a", "b", "absent"]);
    io.printf("getMulti -> %d found\n", len($many));

    # gets + cas: optimistic concurrency (store only if unchanged).
    def item as memcache.Item init memcache.gets($mc, "hits");
    io.printf("cas      -> %s\n", memcache.cas($mc, "hits", "99", 0, $item.cas));

    # A binary value round-trips byte-for-byte via setBytes / getBytes.
    def blob as bytes;
    $blob[] = 0;
    $blob[] = 255;
    $blob[] = 13;
    memcache.setBytes($mc, "blob", $blob, 60);
    io.printf("blob     -> %d bytes back\n", len(memcache.getBytes($mc, "blob")));

    # touch re-arms the TTL; delete removes.
    io.printf("touch    -> %t\n", memcache.touch($mc, "greeting", 120));
    io.printf("delete   -> %t\n", memcache.delete($mc, "greeting"));

    # clean up.
    memcache.delete($mc, "once");
    memcache.delete($mc, "hits");
    memcache.delete($mc, "a");
    memcache.delete($mc, "b");
    memcache.delete($mc, "blob");
    memcache.quit($mc);
} catch (e) {
    io.printf("no memcached server at %s:%d (%s)\n", $opts.host, $opts.port, $e.message);
}
