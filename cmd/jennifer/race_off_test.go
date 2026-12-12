// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build !race

package main

// raceScale widens the shipped module tests' wall-clock budgets under the
// race detector, which slows the in-process interpreter several times over.
const raceScale = 1
