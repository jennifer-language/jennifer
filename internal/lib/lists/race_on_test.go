// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

//go:build race

package listslib

// raceScale widens the cost tests' wall-clock budgets under the race
// detector, which slows them several times over.
const raceScale = 10
