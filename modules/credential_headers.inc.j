# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>
# pragma-jennifer-version: >=0.29.0
#
# credential_headers.inc.j - which request headers carry a credential. This file
# is spliced into the HTTP client modules via `include` and is not a standalone
# module: it relies on the including module's `strings` and `lists`.

# CREDENTIAL_HEADERS (lowercase) are not sent in the clear to a remote host.
def const CREDENTIAL_HEADERS as list of string init [
    "authorization",
    "proxy-authorization",
    "cookie"
];

# hasCredentials reports whether one of the headers carries a credential, in
# any case.
func hasCredentials(headers as map of string to string) as bool {
    for (def name in $headers) {
        if (lists.contains(CREDENTIAL_HEADERS, strings.lower($name))) {
            return true;
        }
    }
    return false;
}
