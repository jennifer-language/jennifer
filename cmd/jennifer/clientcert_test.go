// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	stdnet "net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"jennifer-lang.dev/jennifer/internal/testca"
)

// runCertProgram runs a Jennifer program that checks itself.
func runCertProgram(t *testing.T, prog string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "prog.j")
	if err := os.WriteFile(p, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(p); code != testExitPass {
		t.Fatalf("the program failed with code %d", code)
	}
}

// TestHttpClientCertificate: http presents Options.tlsOptions' certificate
// (M33.31), again after a redirect on the same origin; to another origin only
// with allowInsecureCrossOriginRedirect.
func TestHttpClientCertificate(t *testing.T) {
	ca := testca.New(t, "root")
	serverCert, serverKey := ca.Issue(t, "server")
	cert, key := ca.Issue(t, "app")
	pair, err := tls.X509KeyPair(serverCert, serverKey)
	if err != nil {
		t.Fatal(err)
	}
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewUnstartedServer(h)
		srv.Config.ErrorLog = log.New(io.Discard, "", 0)
		srv.TLS = &tls.Config{Certificates: []tls.Certificate{pair},
			ClientAuth: tls.VerifyClientCertIfGiven, ClientCAs: ca.Pool()}
		srv.StartTLS()
		t.Cleanup(srv.Close)
		return srv.URL
	}
	who := func(w http.ResponseWriter, r *http.Request) {
		name := "nobody"
		if len(r.TLS.PeerCertificates) > 0 {
			name = r.TLS.PeerCertificates[0].Subject.CommonName
		}
		fmt.Fprint(w, name)
	}
	other := serve(who)
	first := serve(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/same":
			http.Redirect(w, r, "/who", http.StatusFound)
		case "/other":
			http.Redirect(w, r, other+"/who", http.StatusFound)
		default:
			who(w, r)
		}
	})
	httpMod, _ := filepath.Abs(filepath.Join("..", "..", "modules", "http.j"))
	runCertProgram(t, fmt.Sprintf(`use testing;
use encoding;
import %q as http;
def const FIRST as string init %q;
def o as http.Options;
$o.maxRedirects = 2;
$o.tlsOptions.caCert = encoding.encode("utf-8", %q);
testing.assertEqual(http.send("GET", FIRST + "/who", {}, "", $o).body, "nobody");
$o.tlsOptions.certPem = encoding.encode("utf-8", %q);
$o.tlsOptions.keyPem = encoding.encode("utf-8", %q);
testing.assertEqual(http.send("GET", FIRST + "/who", {}, "", $o).body, "app");
testing.assertEqual(http.send("GET", FIRST + "/same", {}, "", $o).body, "app");
testing.assertEqual(http.send("GET", FIRST + "/other", {}, "", $o).body, "nobody");
# The caller's options are untouched, so the next request presents it again.
testing.assertEqual(http.send("GET", FIRST + "/who", {}, "", $o).body, "app");
$o.allowInsecureCrossOriginRedirect = true;
testing.assertEqual(http.send("GET", FIRST + "/other", {}, "", $o).body, "app");
`, httpMod, first, ca.PEM, cert, key))
}

// TestSqlClientCertLive opens a real server whose certificate a private CA
// issued, with an account that needs a client certificate. SQL_TLS_IMAGE names
// the server's Docker image (mysql, mariadb or postgres), which the test
// starts and removes; without it the test skips.
func TestSqlClientCertLive(t *testing.T) {
	image := os.Getenv("SQL_TLS_IMAGE")
	if image == "" {
		t.Skip("set SQL_TLS_IMAGE (mysql:8.4, mariadb:11, postgres:17-alpine) to run the sql client certificate test")
	}
	ca := testca.New(t, "root")
	dir := t.TempDir()
	put := func(name string, data []byte) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	put("ca.pem", ca.PEM)
	serverCert, serverKey := ca.Issue(t, "server")
	put("server.pem", serverCert)
	put("server.key", serverKey)
	cert, key := ca.Issue(t, "app")
	certFile, keyFile := put("client.pem", cert), put("client.key", key)
	strangerCert, strangerKey := testca.New(t, "stranger").Issue(t, "app")

	driver, port, user, command := "mysql", "3306", "mysql", "mysqld"
	if strings.HasPrefix(image, "postgres") {
		driver, port, user = "postgres", "5432", "postgres"
		put("init.sql", []byte("CREATE USER app;"))
		put("pg_hba.conf", []byte("local all all trust\nhostssl all app all cert\n"))
		command = "postgres -c ssl=on -c ssl_ca_file=/tls/ca.pem -c ssl_cert_file=/tls/server.pem" +
			" -c ssl_key_file=/tls/server.key -c hba_file=/tls/pg_hba.conf"
	} else {
		put("init.sql", []byte("CREATE USER 'app'@'%' IDENTIFIED BY 'pw' REQUIRE X509; GRANT ALL ON test.* TO 'app'@'%';"))
		if strings.HasPrefix(image, "mariadb") {
			command = "mariadbd"
		}
		command += " --ssl-ca=/tls/ca.pem --ssl-cert=/tls/server.pem --ssl-key=/tls/server.key"
	}
	// The servers refuse a key others can read or own, so root copies the files.
	setup := "cp -r /src /tls && chown -R " + user + " /tls && chmod 700 /tls && chmod 600 /tls/* && " +
		"cp /src/init.sql /docker-entrypoint-initdb.d/ && exec docker-entrypoint.sh " + command
	out, err := exec.Command("docker", "run", "-d", "--rm", "-v", dir+":/src:ro", "-p", "127.0.0.1::"+port,
		"-e", "MYSQL_ROOT_PASSWORD=pw", "-e", "MYSQL_DATABASE=test",
		"-e", "MARIADB_ROOT_PASSWORD=pw", "-e", "MARIADB_DATABASE=test",
		"-e", "POSTGRES_PASSWORD=pw", "-e", "POSTGRES_DB=test",
		"--entrypoint", "sh", image, "-c", setup).Output()
	if err != nil {
		t.Fatalf("docker run: %v", err)
	}
	id := strings.TrimSpace(string(out))
	t.Cleanup(func() {
		if t.Failed() {
			logs, _ := exec.Command("docker", "logs", "--tail", "30", id).CombinedOutput()
			t.Logf("server log:\n%s", logs)
		}
		exec.Command("docker", "rm", "-f", id).Run()
	})
	out, err = exec.Command("docker", "port", id, port).Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	_, hostPort, err := stdnet.SplitHostPort(strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0]))
	if err != nil {
		t.Fatal(err)
	}

	dsn := "app:pw@tcp(127.0.0.1:" + hostPort + ")/test"
	extra := ""
	if driver == "postgres" {
		dsn = "postgres://app@127.0.0.1:" + hostPort + "/test"
		// The DSN's own way, with files.
		extra = fmt.Sprintf("answers(%q, sql.Options{});\n", dsn+"?sslmode=verify-full&sslrootcert="+
			filepath.Join(dir, "ca.pem")+"&sslcert="+certFile+"&sslkey="+keyFile)
	}
	runCertProgram(t, fmt.Sprintf(`use testing;
use encoding;
use sql;
use time;

def const DRIVER as string init %q;
def const DSN as string init %q;
def const CA as bytes init encoding.encode("utf-8", %q);
def const CERT as bytes init encoding.encode("utf-8", %q);
def const KEY as bytes init encoding.encode("utf-8", %q);
def const BAD_CERT as bytes init encoding.encode("utf-8", %q);
def const BAD_KEY as bytes init encoding.encode("utf-8", %q);

func answers(dsn as string, o as sql.Options) {
    def c as sql.Connection init sql.open(DRIVER, $dsn, $o);
    defer sql.close($c);
    def rows as sql.Rows init sql.query($c, "SELECT 42");
    testing.assertTrue(sql.next($rows));
    testing.assertEqual(sql.asInt($rows, 0), 42);
    sql.closeRows($rows);
}

func refused(o as sql.Options) {
    try {
        sql.close(sql.open(DRIVER, DSN, $o));
    } catch (e) {
        return $e.kind;
    }
    return "accepted";
}

def good as sql.Options init sql.Options{caCert: CA, certPem: CERT, keyPem: KEY};
# The server takes a while to start.
for (def i in 0..240) {
    if (refused($good) == "accepted") {
        break;
    }
    time.sleep(time.fromMilliseconds(500));
}
answers(DSN, $good);
%s
# Without a certificate the account is refused by the server; one from another
# CA fails the handshake; without the CA the server is not trusted.
testing.assertEqual(refused(sql.Options{caCert: CA}), "sql");
testing.assertEqual(refused(sql.Options{caCert: CA, certPem: BAD_CERT, keyPem: BAD_KEY}), "net");
testing.assertEqual(refused(sql.Options{certPem: CERT, keyPem: KEY}), "net");
`, driver, dsn, ca.PEM, cert, key, strangerCert, strangerKey, extra))
}
