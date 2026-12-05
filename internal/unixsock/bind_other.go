// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !linux

package unixsock

// bindModed is Linux's; elsewhere bindFile takes its other routes.
func bindModed(string, string) (any, error) { return nil, nil }
