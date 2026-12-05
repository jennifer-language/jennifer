# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * A shape plugin: the area of a circle of the given radius.
 * @module circle
 */
use math;
import "../contract.j";

/** The plugin's display name. */
export def const TITLE as string init "circle";

/**
 * Measure a circle.
 * @param size the radius
 * @return {contract.Report} the report
 */
export func measure(size as float) as contract.Report {
    if ($size < 0.0) {
        throw contract.ShapeError{kind: "shape", message: "negative radius", size: $size};
    }
    return contract.Report{name: TITLE, area: math.PI * $size * $size};
}
