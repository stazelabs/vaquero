package signin

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestLimiter(t *testing.T) {
	c := &clock{time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	l := NewLimiter(5, 30, time.Minute, c.now)
	for i := range 5 {
		if !l.Try("1.1.1.1") {
			t.Fatalf("try %d refused", i+1)
		}
	}
	if l.Try("1.1.1.1") {
		t.Fatal("the 6th try from one address was allowed")
	}
	if !l.Try("2.2.2.2") {
		t.Fatal("another address refused")
	}
	// A refund gives one back.
	l.Refund("1.1.1.1")
	if !l.Try("1.1.1.1") {
		t.Fatal("refund did not give a try back")
	}
	c.t = c.t.Add(time.Minute + time.Second)
	if !l.Try("1.1.1.1") {
		t.Fatal("still refused after the window")
	}

	l = NewLimiter(5, 30, time.Minute, c.now)
	for i := range 30 {
		if !l.Try(fmt.Sprintf("10.0.0.%d", i)) {
			t.Fatalf("address %d refused", i)
		}
	}
	if l.Try("10.0.0.99") {
		t.Fatal("the 31st try across addresses was allowed")
	}
	c.t = c.t.Add(time.Minute + time.Second)
	if !l.Try("10.0.0.99") {
		t.Fatal("still refused after the window")
	}
}

func TestLimiterParallelBurst(t *testing.T) {
	l := NewLimiter(5, 1000, time.Minute, nil)
	var ok atomic.Int32
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			if l.Try("1.1.1.1") {
				ok.Add(1)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 5 {
		t.Fatalf("%d tries passed, want 5", ok.Load())
	}
}

func TestCheckConcurrencyCap(t *testing.T) {
	l := NewLimiter(5, 30, time.Minute, nil)
	var cur, peak atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			_, err := l.Check(context.Background(), func() bool {
				n := cur.Add(1)
				for {
					p := peak.Load()
					if n <= p || peak.CompareAndSwap(p, n) {
						break
					}
				}
				time.Sleep(5 * time.Millisecond)
				cur.Add(-1)
				return true
			})
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if peak.Load() > 2 || peak.Load() < 1 {
		t.Fatalf("peak %d, want at most 2", peak.Load())
	}
}

func TestCheckCancelled(t *testing.T) {
	l := NewLimiter(5, 30, time.Minute, nil)
	l.slots <- struct{}{}
	l.slots <- struct{}{} // full
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	_, err := l.Check(ctx, func() bool { ran = true; return true })
	if err == nil || ran {
		t.Fatalf("err %v, ran %v", err, ran)
	}
}

func TestLimiterBoundedMemory(t *testing.T) {
	c := &clock{time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	l := NewLimiter(5, 1<<30, time.Minute, c.now)
	for i := range maxAddrs {
		l.Try(fmt.Sprintf("a%d", i))
	}
	if l.Try("new") {
		t.Fatal("an address with no room was allowed")
	}
	if len(l.addrs) > maxAddrs {
		t.Fatalf("%d addresses held", len(l.addrs))
	}
	if !l.Try("a1") {
		t.Fatal("a known address under its limit was refused")
	}
	c.t = c.t.Add(2 * time.Minute)
	if !l.Try("new") {
		t.Fatal("expired entries not dropped")
	}
}
