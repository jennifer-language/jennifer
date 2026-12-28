// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import "jennifer-lang.dev/jennifer/internal/types"

// testFunc is a minimal Func for the runtime's own tests, which build func
// values without an engine: a named function of no parameters.
type testFunc struct {
	name string
}

func (f *testFunc) FuncName() string                  { return f.name }
func (f *testFunc) FuncParamCount() int               { return 0 }
func (f *testFunc) FuncParamType(k int) types.Type    { return types.Type{} }
func (f *testFunc) FuncResult() *types.Type           { return nil }
func (f *testFunc) FuncReturnsOwned() bool            { return false }
func (f *testFunc) FuncOptional() bool                { return false }
func (f *testFunc) FuncVariadic() bool                { return false }
func (f *testFunc) FuncTypeParams() []types.TypeParam { return nil }
