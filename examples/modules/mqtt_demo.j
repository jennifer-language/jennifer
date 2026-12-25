#!/usr/bin/env -S jennifer run
# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Publish and subscribe over MQTT with the mqtt module.
 * Needs an MQTT broker listening on 127.0.0.1:1883 (e.g. mosquitto) and the default `jennifer`
 * binary (the module uses `net`). With no broker running it prints the connection error rather than
 * failing. Not a golden test (it needs a live broker); it demonstrates the surface.
 * @module mqtt_demo
 */
use io;
use encoding;
import "../../modules/mqtt.j" as mqtt;
import "../../modules/transport.j" as transport;

# The zero Options is a clean session with no Last-Will, no credentials and the
# default queue caps; set the fields this connection needs.
def opts as mqtt.Options;
$opts.host = "127.0.0.1";
$opts.port = 1883;
$opts.clientId = "jennifer-demo";
$opts.keepaliveSec = 30;
$opts.security = transport.Security.None;

try {
    def c as mqtt.Client init mqtt.connect($opts);
    io.printf("connected\n");

    $c = mqtt.subscribe($c, "jennifer/demo");
    io.printf("subscribed to jennifer/demo\n");

    # Publish a few messages; the broker routes each back to our subscription.
    for (def i in 0..3) {
        mqtt.publish($c, "jennifer/demo", "message {$i}");
    }

    # Drain what came back, waiting up to 1s per message.
    def seen as int init 0;
    def draining as bool init true;
    while ($draining) {
        def msgs as list of mqtt.Message init mqtt.poll($c, 1000);
        if (len($msgs) > 0) {
            def m as mqtt.Message init $msgs[0];
            io.printf("  %s -> %s\n", $m.topic, encoding.decode("utf-8", $m.payload));
            $seen = $seen + 1;
            if ($seen == 3) {
                $draining = false;
            }
        } else {
            # Nothing pending within the window - stop draining.
            $draining = false;
        }
    }

    mqtt.disconnect($c);
    io.printf("disconnected\n");
} catch (err) {
    io.printf("mqtt demo needs a broker on 127.0.0.1:1883: %s\n", $err.message);
}
