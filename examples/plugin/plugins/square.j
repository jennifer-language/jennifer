# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A shape plugin: the area of a square of the given side.
 * @module square
 */
import "../contract.j";

/** The plugin's display name. */
export def const TITLE as string init "square";

/**
 * Measure a square.
 * @param size the side
 * @return {contract.Report} the report
 */
export func measure(size as float) as contract.Report {
    return contract.Report{name: TITLE, area: $size * $size};
}
