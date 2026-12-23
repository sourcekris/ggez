package apex

import (
	"context"
	"testing"
	"time"
)

func TestDecodeEventAndListener(t *testing.T) {
	ev := DecodeEvent([]byte{0xB2, 0x02, 0, 0, 0, 0, 0, 0}, time.Now())
	if ev.Kind != "profile_switch" || ev.Opcode != 0xB2 {
		t.Fatalf("unexpected profile_switch decode: %+v", ev)
	}

	ft := newFakeTransport()
	ft.info.UsagePage = NotifyUsagePage
	ft.inputQueue = [][]byte{
		makeInputReply(0x38, 0x61, 0x10, 0x00),
	}
	ln, err := NewEventListener(ft)
	if err != nil {
		t.Fatalf("NewEventListener: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	got, err := ln.ReadEvent(ctx)
	if err != nil {
		t.Fatalf("ReadEvent: %v", err)
	}
	if got.Kind != "switch_config" || got.Opcode != 0x38 {
		t.Fatalf("unexpected ReadEvent result: %+v", got)
	}

	// Next read hits timeout until context cancels cleanly.
	ctx2, cancel2 := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel2()
	if _, err := ln.ReadEvent(ctx2); err == nil {
		t.Fatalf("expected context deadline error when no more events arrive")
	}
}
