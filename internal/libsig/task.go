// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package libsig

func init() {
	add("task", `
wait(task of any) any -- Blocks until the task finishes and returns its value, or rethrows its error.
poll(task of any) bool -- Reports without blocking whether the task has completed.
discard(task of any) null -- Marks the task fire-and-forget so the exit-time check for unwaited tasks skips it; does not block.
waitAll(list of task of any) list of any -- Blocks until every task finishes and returns their values in list order, rethrowing the first error.
waitAny(list of task of any) int -- Blocks until any of the tasks finishes and returns its index in the list.
cancel(task of any) null -- Requests cooperative cancellation of the task; does not block.
cancelled() bool -- Reports whether the current spawn body has been cancelled; always false on the main program.
waitTimeout(task of any, int) any -- Waits as wait does, but throws "timeout" if the task does not finish within the milliseconds given.
waitAnyTimeout(list of task of any, int) int -- Waits as waitAny does, but throws "timeout" if no task finishes within the milliseconds given.
waitAllTimeout(list of task of any, int) list of any -- Waits as waitAll does, but throws "timeout" if not all finish within the milliseconds given; the tasks keep running.
setAllocBudget(int) null -- Sets an allocation budget in bytes for the calling task, past which its next counted operation throws "limit".
allocatedBytes() int -- Returns the bytes counted so far by the calling task's allocation budget, 0 without one.
`)
}
