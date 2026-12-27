// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TestSqlPoolLive runs sql.Options' pool limits (M33.14) against a real
// server: with maxOpen 2 a third query waits for a connection and then runs,
// one that waits past queryTimeoutMs throws, and an idle connection is closed
// after maxIdleTimeMs. Gated like TestSqlmigrateRunner.
func TestSqlPoolLive(t *testing.T) {
	driver, dsn := os.Getenv("ORM_TEST_DRIVER"), os.Getenv("ORM_TEST_DSN")
	if driver == "" || dsn == "" {
		t.Skip("set ORM_TEST_DRIVER and ORM_TEST_DSN to run the sql pool test")
	}
	pause := "DO SLEEP(1)"
	if driver == "postgres" {
		pause = "SELECT pg_sleep(1)"
	}
	prog := fmt.Sprintf(`use testing;
use sql;
use strings;
use task;
use time;

def const DRIVER as string init %q;
def const DSN as string init %q;
def const PAUSE as string init %q;

func pause(c as sql.Connection) as int {
    sql.exec($c, PAUSE);
    return 1;
}

func threeAtOnce(c as sql.Connection) {
    def tasks as list of task of int init [];
    for (def i in 0..3) {
        $tasks[] = spawn { return pause($c); };
    }
    for (def t in $tasks) {
        task.wait($t);
    }
}

def two as sql.Connection init sql.open(DRIVER, DSN, sql.Options{maxOpen: 2, maxIdleTimeMs: 300});
defer sql.close($two);
def before as int init time.unixMilliseconds(time.now());
threeAtOnce($two);
testing.assertTrue(time.unixMilliseconds(time.now()) - $before >= 1900);
def s as sql.PoolStats init sql.stats($two);
testing.assertEqual($s.waitCount, 1);
testing.assertTrue($s.waitMs >= 900);
testing.assertTrue($s.open <= 2);
for (def i in 0..100) {
    if (sql.stats($two).open == 0) {
        break;
    }
    time.sleep(time.fromMilliseconds(100));
}
testing.assertEqual(sql.stats($two).open, 0);

def hurried as sql.Connection init sql.open(DRIVER, DSN, sql.Options{maxOpen: 1, queryTimeoutMs: 300});
defer sql.close($hurried);
def tx as sql.Tx init sql.begin($hurried);
defer sql.rollback($tx);
def got as string init "";
try {
    sql.exec($hurried, PAUSE);
} catch (e) {
    $got = $e.kind + ": " + $e.message;
}
testing.assertTrue(strings.startsWith($got, "timeout: "));
testing.assertTrue(strings.contains($got, "all 1 connections of the pool in use"));
`, driver, dsn, pause)
	progPath := filepath.Join(t.TempDir(), "pool.j")
	if err := os.WriteFile(progPath, []byte(prog), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := loadForTest(progPath); code != testExitPass {
		t.Fatalf("sql pool program failed with code %d", code)
	}
}
