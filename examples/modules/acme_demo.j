# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

# acme_demo.j - obtain a TLS certificate from an ACME CA (Let's Encrypt). The
# networked flow needs a real CA account and a domain you control, so this demo
# runs the offline parts (generate a key, compute the HTTP-01 / DNS-01 challenge
# responses) and defines `getCertificate` - the full HTTP-01 orchestration - for
# you to run against a CA's *staging* endpoint.
#
#     jennifer run examples/modules/acme_demo.j

use io;
use crypto;
import "../../modules/acme.j" as acme;

# An account key (EC P-256 -> ES256, or crypto.keypair("rsa2048").private -> RS256).
def key as bytes init crypto.keypair("p256").private;
io.printf("account key (PEM, %d bytes) generated\n", len($key));

# Build a client by hand to show the offline challenge math (real code uses
# acme.connect, which fetches the CA directory over the network).
def client as acme.Client init acme.Client{
    directory: "",
    newNonce: "",
    newAccount: "",
    newOrder: "",
    accountKey: $key,
    alg: "ES256",
    kid: "",
    allowInsecureHttp: false
};

# For a challenge token TOKEN the CA hands you:
def token as string init "sample-challenge-token";
io.printf(
    "\nHTTP-01: serve this at /.well-known/acme-challenge/%s\n  %s\n",
    $token,
    acme.keyAuthorization($client, $token));
io.printf(
    "\nDNS-01: set this TXT at _acme-challenge.<domain>\n  %s\n",
    acme.dnsRecord($client, $token));

# getCertificate runs the whole HTTP-01 flow against a CA. `serveChallenge` is
# your job: publish the key authorization at the well-known path (e.g. with the
# `web` / `httpd` server) before this returns from `accept`.
func getCertificate(directoryUrl as string, email as string, domains as list of string) {
    def accountKey as bytes init crypto.keypair("p256").private;
    def session as acme.Client init acme.connect($directoryUrl, $accountKey);
    $session = acme.register($session, $email);

    def order as acme.Order init acme.order($session, $domains);
    for (def authzUrl in $order.authorizations) {
        def authz as acme.Authorization init acme.authorization($session, $authzUrl);
        def ch as acme.Challenge init acme.challenge("http-01", $authz);
        # Publish acme.keyAuthorization($session, $ch.token) at
        # /.well-known/acme-challenge/$ch.token on http://$authz.domain, then:
        acme.accept($session, $ch.url);
        acme.waitAuthorization(
            $session,
            $authzUrl,
            acme.PollOptions{intervalMs: 2000, maxTries: 30});
    }

    # A separate certificate key, and a CSR for the domains.
    def certKey as bytes init crypto.keypair("p256").private;
    def request as bytes init crypto.csr($certKey, $domains);
    def issued as acme.Order init acme.finalizeOrder(
        $session,
        $order,
        $request,
        acme.PollOptions{intervalMs: 2000, maxTries: 30});
    return acme.downloadCertificate($session, $issued);
}

io.printf("\n(getCertificate is defined; run it against a CA staging endpoint)\n");
