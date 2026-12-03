# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * Strings, escape sequences, and a printf format with a `%s` argument.
 * @module greeting
 */

use io;

def name as string init "Jennifer";
io.printf("hello, %s!\n", $name);
