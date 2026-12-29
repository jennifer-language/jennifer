// SPDX-License-Identifier: LGPL-3.0-only
// SPDX-FileCopyrightText: Copyright (C) 2026 mplx <mplx@jennifer-lang.dev>

package runtime

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
	"unsafe"
)

func checkStr(t *testing.T, what string, v Value, want string) {
	t.Helper()
	if v.Str() != want {
		t.Fatalf("%s: %d bytes %.40q..., want %d bytes %.40q...", what, len(v.Str()), v.Str(), len(want), want)
	}
	if v.RuneLen() != utf8.RuneCountInString(want) {
		t.Fatalf("%s: rune count %d, want %d", what, v.RuneLen(), utf8.RuneCountInString(want))
	}
}

// grown returns a value of the text base whose buffer has room.
func grown(base string) Value {
	k := len(base) - 2
	v := AppendStr(AppendStr(StringVal(base[:k]), StringVal(base[k:k+1])), StringVal(base[k+1:]))
	if v.tail() == nil {
		panic("no room")
	}
	return v
}

func TestAppendStrInPlace(t *testing.T) {
	base := strings.Repeat("ab", 200)
	v := grown(base)
	w := AppendStr(v, StringVal("é!"))
	if unsafe.StringData(w.Str()) != unsafe.StringData(v.Str()) {
		t.Error("the append copied although the buffer had room")
	}
	checkStr(t, "v", v, base)
	checkStr(t, "w", w, base+"é!")
	// v no longer ends where its buffer does: a second append from it copies.
	x := AppendStr(v, StringVal("other"))
	checkStr(t, "x", x, base+"other")
	checkStr(t, "w after x", w, base+"é!")
	// Itself on the right, and an empty right side.
	checkStr(t, "w+w", AppendStr(w, w), base+"é!"+base+"é!")
	checkStr(t, "w+empty", AppendStr(w, StringVal("")), base+"é!")
	checkStr(t, "w after w+w", w, base+"é!")
	// A stored string leaves the buffer of the one it replaces behind.
	w.SetStr("short")
	if w.tail() != nil {
		t.Error("SetStr kept the old buffer")
	}
	// Halves of a rune joined by an append count as one.
	half := AppendStr(grown(base), StringVal("\xe2\x82"))
	checkStr(t, "joined rune", AppendStr(half, StringVal("\xac")), base+"€")
}

// One append costs what a plain concatenation does; the ones after it make
// room for more.
func TestAppendStrRoom(t *testing.T) {
	v := StringVal(strings.Repeat("a", 1000))
	one := AppendStr(v, StringVal("b"))
	if one.tail() != nil {
		t.Error("the first append reserved room")
	}
	if n := AppendStrBytes(v, 1); n != 1001 {
		t.Errorf("first append: %d bytes, want 1001", n)
	}
	if n := AppendStrBytes(one, 1); n != 1503 {
		t.Errorf("second append: %d bytes, want 1503", n)
	}
	two := AppendStr(one, StringVal("b"))
	if n := AppendStrBytes(two, 1); n != 1 {
		t.Errorf("third append: %d bytes, want 1", n)
	}
	if n := AppendStrBytes(two, 502); n != 2256 {
		t.Errorf("append past the room: %d bytes, want 2256", n)
	}
}

// Many tasks appending to copies of one string: at most one writes into the
// shared buffer, each sees its own result and the original stays.
func TestAppendStrConcurrent(t *testing.T) {
	base := strings.Repeat("xyz", 300)
	for round := 0; round < 200; round++ {
		v := grown(base)
		const tasks = 8
		got := make([]Value, tasks)
		var wg sync.WaitGroup
		for k := range got {
			wg.Add(1)
			go func() {
				defer wg.Done()
				w := v
				for j := 0; j < 20; j++ {
					w = AppendStr(w, StringVal(fmt.Sprintf("<%d.%d>", k, j)))
				}
				got[k] = w
			}()
		}
		wg.Wait()
		checkStr(t, "original", v, base)
		for k := range got {
			var want strings.Builder
			want.WriteString(base)
			for j := 0; j < 20; j++ {
				fmt.Fprintf(&want, "<%d.%d>", k, j)
			}
			checkStr(t, fmt.Sprintf("task %d", k), got[k], want.String())
		}
	}
}
