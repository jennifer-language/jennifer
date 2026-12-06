# SPDX-License-Identifier: LGPL-3.0-only
# SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

/**
 * The contract between the host (main.j) and its plugins: the struct types
 * both sides exchange. Host and plugins import this one file, so a value of
 * it has the same type on both sides of a plugin function call.
 * @module contract
 */

/**
 * A measured shape, returned by every plugin's `measure`.
 * @field name {string} the plugin's title
 * @field area {float} the area
 */
export def struct Report {
    name as string,
    area as float
};

/**
 * Thrown by a plugin for a size it cannot measure.
 * @field kind {string} the error kind, "shape"
 * @field message {string} what is wrong
 * @field size {float} the refused size
 */
export def struct ShapeError {
    kind as string,
    message as string,
    size as float
};
