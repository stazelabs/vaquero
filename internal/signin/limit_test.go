package signin

import (
	"fmt"
	"testing"
	"time"
)

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func TestLimiter(t *testing.T) {
	c := &clock{time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	l := NewLimiter(5, 30, time.Minute, c.now)
	for i := range 5 {
		if !l.Allow("1.1.1.1") {
			t.Fatalf("try %d refused", i+1)
		}
		l.Fail("1.1.1.1")
	}
	if l.Allow("1.1.1.1") {
		t.Fatal("the 6th failure from one address was allowed")
	}
	if !l.Allow("2.2.2.2") {
		t.Fatal("another address refused")
	}
	c.t = c.t.Add(time.Minute + time.Second)
	if !l.Allow("1.1.1.1") {
		t.Fatal("still refused after the window")
	}

	// The total.
	l = NewLimiter(5, 30, time.Minute, c.now)
	for i := range 30 {
		a := fmt.Sprintf("10.0.0.%d", i)
		if !l.Allow(a) {
			t.Fatalf("address %d refused", i)
		}
		l.Fail(a)
	}
	if l.Allow("10.0.0.99") {
		t.Fatal("the 31st failure across addresses was allowed")
	}
	c.t = c.t.Add(time.Minute + time.Second)
	if !l.Allow("10.0.0.99") {
		t.Fatal("still refused after the window")
	}
}

func TestLimiterBoundedMemory(t *testing.T) {
	c := &clock{time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)}
	l := NewLimiter(5, 1<<30, time.Minute, c.now)
	for i := range maxAddrs {
		l.Fail(fmt.Sprintf("a%d", i))
	}
	if l.Allow("new") {
		t.Fatal("an address with no room was allowed")
	}
	l.Fail("new")
	if len(l.addrs) > maxAddrs {
		t.Fatalf("%d addresses held", len(l.addrs))
	}
	if !l.Allow("a1") && len(l.addrs["a1"]) < 5 {
		t.Fatal("a known address under its limit was refused")
	}
	c.t = c.t.Add(2 * time.Minute)
	if !l.Allow("new") {
		t.Fatal("expired entries not dropped")
	}
}
