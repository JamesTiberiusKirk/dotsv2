package main

import (
	"testing"
	"time"
)

func TestBinWatch(t *testing.T) {
	old := binStamp{mtime: time.Unix(1, 0), size: 10, ino: 1}
	half := binStamp{mtime: time.Unix(2, 0), size: 3, ino: 2}
	full := binStamp{mtime: time.Unix(3, 0), size: 12, ino: 2}
	w := binWatch{running: old, last: old}
	for i, c := range []struct {
		now  binStamp
		ok   bool
		want bool
	}{
		{old, true, false},         // nothing new
		{binStamp{}, false, false}, // file gone mid-install
		{half, true, false},        // being written
		{full, true, false},        // changed again: not settled yet
		{full, true, true},         // held still
		{old, true, false},         // the same old file put back
		{old, true, false},
	} {
		if got := w.ready(c.now, c.ok); got != c.want {
			t.Errorf("step %d: got %v", i, got)
		}
	}
}
